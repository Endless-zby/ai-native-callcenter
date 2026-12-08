// SPDX-License-Identifier: Apache-2.0

package scheduledtask

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/catalog"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

const DefaultThresholdSec = 1800

type Channel string

const (
	ChannelSMS          Channel = "SMS"
	ChannelWebhook      Channel = "WEBHOOK"
	ChannelDSHWorkbench Channel = "DSH_WORKBENCH"
)

type Status string

const (
	StatusDisabled     Status = "DISABLED"
	StatusOutsideHours Status = "OUTSIDE_HOURS"
	StatusUnknown      Status = "UNKNOWN"
	StatusAvailable    Status = "AVAILABLE"
	StatusUnavailable  Status = "UNAVAILABLE"
)

type DeliveryStatus string

const (
	DeliveryStatusPending  DeliveryStatus = "PENDING"
	DeliveryStatusAccepted DeliveryStatus = "ACCEPTED"
	DeliveryStatusFailed   DeliveryStatus = "FAILED"
	DeliveryStatusUnknown  DeliveryStatus = "UNKNOWN"
)

var (
	ErrNotFound    = errors.New("scheduled task not found")
	ErrConflict    = errors.New("scheduled task changed")
	ErrRateLimited = errors.New("test notification rate limit")
	ErrNoDelivery  = errors.New("no scheduled task delivery due")
)

type ValidationError struct {
	Field string
	Rule  string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Rule }

type Task struct {
	ID                  uuid.UUID
	Revision            int64
	Name                string
	DIDID               uuid.UUID
	FlowID              uuid.UUID
	QueueID             uuid.UUID
	QueueIDs            []uuid.UUID
	ThresholdSec        int
	IsEnabled           bool
	Window              *Window
	Channel             Channel
	Recipients          []string
	SMSContent          string
	DSHNotification     tasknotify.DSHNotification
	Status              Status
	AvailableAgentCount *int
	UnavailableSinceAt  *time.Time
	LastCheckedAt       *time.Time
	HasAlerted          bool
}

type Window struct {
	Timezone  string `json:"timezone"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
}

type Delivery struct {
	ID                 uuid.UUID
	TaskID             uuid.UUID
	Channel            Channel
	Recipient          string
	TaskName           string
	DIDNumber          string
	QueueName          string
	ThresholdSec       int
	UnavailableSinceAt *time.Time
	IsTest             bool
	Status             DeliveryStatus
	Attempts           int
	CreatedAt          time.Time
	UpdatedAt          time.Time
	NextAttemptAt      time.Time
	ProviderMessageID  string
	SMSContent         string
	DSHNotification    tasknotify.DSHNotification
	LastError          string
}

type Store interface {
	List(context.Context) ([]Task, error)
	Create(context.Context, Task) (Task, error)
	Update(context.Context, Task) (Task, error)
	Delete(context.Context, uuid.UUID) error
	Observe(context.Context, Task, *time.Time, bool, []Delivery) error
	Deliveries(context.Context, uuid.UUID) ([]Delivery, error)
	EnqueueTest(context.Context, uuid.UUID, int64, []Delivery, time.Time) error
	Claim(context.Context, time.Time, []uuid.UUID) (Delivery, error)
	Finish(context.Context, Delivery) error
}

type Catalog interface {
	DIDs(context.Context) ([]catalog.DID, error)
	Queues(context.Context) ([]catalog.Queue, error)
	QueueAgents(context.Context, uuid.UUID) ([]catalog.QueueAgent, error)
}

type AvailabilityReader interface {
	AvailableAgentIDs(context.Context, []uuid.UUID) ([]uuid.UUID, error)
}

type Service struct {
	store        Store
	catalog      Catalog
	availability AvailabilityReader
	channels     map[Channel]tasknotify.Sender
	history      *ReadyHistory
}

func New(store Store, catalog Catalog, availability AvailabilityReader, channels map[Channel]tasknotify.Sender, history *ReadyHistory) *Service {
	return &Service{store: store, catalog: catalog, availability: availability, channels: channels, history: history}
}

type ReadyHistory struct {
	mu          sync.Mutex
	lastReadyAt map[uuid.UUID]time.Time
}

func (history *ReadyHistory) Record(agentID uuid.UUID, at time.Time) {
	history.mu.Lock()
	defer history.mu.Unlock()
	if history.lastReadyAt == nil {
		history.lastReadyAt = make(map[uuid.UUID]time.Time)
	}
	if at.After(history.lastReadyAt[agentID]) {
		history.lastReadyAt[agentID] = at
	}
}

func (history *ReadyHistory) latest(agentIDs []uuid.UUID) time.Time {
	history.mu.Lock()
	defer history.mu.Unlock()
	var latest time.Time
	for _, agentID := range agentIDs {
		if at := history.lastReadyAt[agentID]; at.After(latest) {
			latest = at
		}
	}
	return latest
}

func (s *Service) List(ctx context.Context) ([]Task, error) { return s.store.List(ctx) }

func (s *Service) Channels() []Channel {
	channels := make([]Channel, 0, len(s.channels))
	for channel := range s.channels {
		channels = append(channels, channel)
	}
	slices.Sort(channels)
	return channels
}

func (s *Service) Create(ctx context.Context, task Task) (Task, error) {
	task.ID = uuid.Must(uuid.NewV7())
	if err := s.validate(ctx, &task); err != nil {
		return Task{}, err
	}
	return s.store.Create(ctx, task)
}

func (s *Service) Update(ctx context.Context, task Task) (Task, error) {
	if err := s.validate(ctx, &task); err != nil {
		return Task{}, err
	}
	return s.store.Update(ctx, task)
}

func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	return s.store.Delete(ctx, id)
}

func (s *Service) Deliveries(ctx context.Context, id uuid.UUID) ([]Delivery, error) {
	return s.store.Deliveries(ctx, id)
}

func (s *Service) Test(ctx context.Context, id uuid.UUID) ([]Delivery, error) {
	tasks, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	index := slices.IndexFunc(tasks, func(task Task) bool { return task.ID == id })
	if index < 0 {
		return nil, ErrNotFound
	}
	task := tasks[index]
	if s.channels[task.Channel] == nil {
		return nil, &ValidationError{Field: "channel", Rule: "CHANNEL_NOT_CONFIGURED"}
	}
	if task.Channel == ChannelDSHWorkbench {
		if err := validateDSHNotification(&task); err != nil {
			return nil, err
		}
	}
	_, queues, err := s.findTarget(ctx, task)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	deliveries := newDeliveries(task, queues, now, true)
	if err := s.store.EnqueueTest(ctx, id, task.Revision, deliveries, now); err != nil {
		return nil, err
	}
	return deliveries, nil
}

var mobile = regexp.MustCompile(`^1[3-9][0-9]{9}$`)

func (s *Service) validate(ctx context.Context, task *Task) error {
	task.Name = strings.TrimSpace(task.Name)
	if task.Name == "" || utf8.RuneCountInString(task.Name) > 80 || strings.ContainsRune(task.Name, 0) {
		return &ValidationError{Field: "name", Rule: "INVALID_NAME"}
	}
	if task.ThresholdSec < 60 || task.ThresholdSec > 86400 {
		return &ValidationError{Field: "thresholdSec", Rule: "OUT_OF_RANGE"}
	}
	if task.Window != nil {
		if err := task.Window.validate(); err != nil {
			return err
		}
	}
	if task.Channel != ChannelSMS && task.Channel != ChannelWebhook && task.Channel != ChannelDSHWorkbench {
		return &ValidationError{Field: "channel", Rule: "INVALID_CHANNEL"}
	}
	if task.Channel == ChannelSMS {
		task.SMSContent = strings.TrimSpace(task.SMSContent)
		if strings.ContainsRune(task.SMSContent, 0) {
			return &ValidationError{Field: "smsContent", Rule: "INVALID_SMS_CONTENT"}
		}
		sms, isConfigured := s.channels[ChannelSMS].(*tasknotify.SMS)
		if utf8.RuneCountInString(task.SMSContent) > tasknotify.MaxSMSContentLength ||
			(task.SMSContent != "" && isConfigured && !sms.ContentFits(task.SMSContent)) {
			return &ValidationError{Field: "smsContent", Rule: "SMS_CONTENT_TOO_LONG"}
		}
	} else {
		task.SMSContent = ""
	}
	if task.Channel == ChannelDSHWorkbench {
		if err := validateDSHNotification(task); err != nil {
			return err
		}
	} else {
		task.DSHNotification = tasknotify.DSHNotification{}
	}
	if task.IsEnabled && s.channels[task.Channel] == nil {
		return &ValidationError{Field: "channel", Rule: "CHANNEL_NOT_CONFIGURED"}
	}
	if len(task.Recipients) < 1 || len(task.Recipients) > 10 {
		return &ValidationError{Field: "recipients", Rule: "OUT_OF_RANGE"}
	}
	seen := make(map[string]bool, len(task.Recipients))
	for index, recipient := range task.Recipients {
		recipient = strings.TrimSpace(recipient)
		if task.Channel == ChannelSMS {
			recipient = strings.TrimPrefix(recipient, "+86")
			if !mobile.MatchString(recipient) {
				return &ValidationError{Field: "recipients", Rule: "INVALID_MOBILE_NUMBER"}
			}
		}
		if recipient == "" || utf8.RuneCountInString(recipient) > 120 || strings.ContainsRune(recipient, 0) || seen[recipient] {
			return &ValidationError{Field: "recipients", Rule: "INVALID_RECIPIENTS"}
		}
		task.Recipients[index], seen[recipient] = recipient, true
	}
	task.Status = StatusDisabled
	if task.IsEnabled {
		task.Status = StatusUnknown
	}
	flowID, queues, err := s.findTarget(ctx, *task)
	if err != nil {
		return err
	}
	queueIDs := observedQueueIDs(queues)
	if task.QueueID != uuid.Nil && !slices.Contains(queueIDs, task.QueueID) {
		return &ValidationError{Field: "queueId", Rule: "FALLBACK_QUEUE_MISMATCH"}
	}
	task.FlowID, task.QueueID, task.QueueIDs = flowID, queueIDs[0], queueIDs
	return nil
}

func validateDSHNotification(task *Task) error {
	options := &task.DSHNotification
	options.ChannelCode = strings.TrimSpace(options.ChannelCode)
	if !options.IsChannelCodeValid() {
		return &ValidationError{Field: "dshNotification", Rule: "INVALID_DSH_CHANNEL"}
	}
	if options.TargetType == "" {
		options.TargetType = tasknotify.DSHTargetUser
	}
	options.Title, options.Text = strings.TrimSpace(options.Title), strings.TrimSpace(options.Text)
	if options.TargetType != tasknotify.DSHTargetUser && options.TargetType != tasknotify.DSHTargetDepartment && options.TargetType != tasknotify.DSHTargetAll ||
		utf8.RuneCountInString(options.Title) > 200 || utf8.RuneCountInString(options.Text) > 2000 ||
		strings.ContainsRune(options.Title, 0) || strings.ContainsRune(options.Text, 0) {
		return &ValidationError{Field: "dshNotification", Rule: "INVALID_DSH_NOTIFICATION"}
	}
	if options.TargetType == tasknotify.DSHTargetAll && (len(task.Recipients) != 1 || task.Recipients[0] != "ALL") {
		return &ValidationError{Field: "recipients", Rule: "INVALID_RECIPIENTS"}
	}
	if options.TargetType == tasknotify.DSHTargetUser {
		for _, recipient := range task.Recipients {
			if _, err := options.UserID(strings.TrimSpace(recipient)); err != nil {
				return &ValidationError{Field: "recipients", Rule: "INVALID_DSH_UID"}
			}
		}
	}
	return nil
}

func (s *Service) findTarget(ctx context.Context, task Task) (uuid.UUID, []catalog.Queue, error) {
	dids, err := s.catalog.DIDs(ctx)
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("read scheduled task DIDs: %w", err)
	}
	queues, err := s.catalog.Queues(ctx)
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("read scheduled task queues: %w", err)
	}
	flowID := task.FlowID
	if flowID == uuid.Nil && task.DIDID != uuid.Nil {
		index := slices.IndexFunc(dids, func(did catalog.DID) bool {
			return did.ID == task.DIDID && did.IsEnabled && did.AllowInbound && did.FlowID != nil
		})
		if index < 0 {
			return uuid.Nil, nil, &ValidationError{Field: "didId", Rule: "INBOUND_BOT_DID_REQUIRED"}
		}
		flowID = *dids[index].FlowID
	}
	fallbackQueues := botQueues(dids, queues)[flowID]
	if len(fallbackQueues) == 0 {
		return uuid.Nil, nil, &ValidationError{Field: "flowId", Rule: "ENABLED_FALLBACK_QUEUES_REQUIRED"}
	}
	return flowID, fallbackQueues, nil
}

func botQueues(dids []catalog.DID, queues []catalog.Queue) map[uuid.UUID][]catalog.Queue {
	enabled := make(map[uuid.UUID]catalog.Queue, len(queues))
	for _, queue := range queues {
		if queue.IsEnabled {
			enabled[queue.ID] = queue
		}
	}
	type route struct {
		flowID  uuid.UUID
		queueID uuid.UUID
	}
	seen := make(map[route]bool)
	targets := make(map[uuid.UUID][]catalog.Queue)
	for _, did := range dids {
		if !did.IsEnabled || !did.AllowInbound || did.FlowID == nil || did.FallbackQueueID == nil {
			continue
		}
		queue, exists := enabled[*did.FallbackQueueID]
		key := route{flowID: *did.FlowID, queueID: *did.FallbackQueueID}
		if exists && !seen[key] {
			seen[key] = true
			targets[key.flowID] = append(targets[key.flowID], queue)
		}
	}
	for _, fallbackQueues := range targets {
		slices.SortFunc(fallbackQueues, func(left, right catalog.Queue) int {
			return bytes.Compare(left.ID[:], right.ID[:])
		})
	}
	return targets
}

func observedQueueIDs(queues []catalog.Queue) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(queues))
	for _, queue := range queues {
		ids = append(ids, queue.ID)
	}
	return ids
}

func (window *Window) validate() error {
	if len(window.Timezone) > 80 || window.Timezone == "" || window.Timezone == "Local" {
		return &ValidationError{Field: "window", Rule: "INVALID_TIMEZONE"}
	}
	if _, err := time.LoadLocation(window.Timezone); err != nil {
		return &ValidationError{Field: "window", Rule: "INVALID_TIMEZONE"}
	}
	for _, clock := range []string{window.StartTime, window.EndTime} {
		if _, err := time.Parse("15:04", clock); err != nil || len(clock) != 5 {
			return &ValidationError{Field: "window", Rule: "INVALID_WINDOW_TIME"}
		}
	}
	if window.StartTime == window.EndTime {
		return &ValidationError{Field: "window", Rule: "INVALID_WINDOW_TIME"}
	}
	return nil
}

func (window *Window) period(at time.Time) (string, bool) {
	if window == nil {
		return "", true
	}
	location, err := time.LoadLocation(window.Timezone)
	if err != nil {
		return "", false
	}
	at = at.In(location)
	clock := at.Format("15:04")
	if window.StartTime < window.EndTime {
		return at.Format(time.DateOnly), window.StartTime <= clock && clock < window.EndTime
	}
	if clock >= window.StartTime {
		return at.Format(time.DateOnly), true
	}
	if clock < window.EndTime {
		return at.AddDate(0, 0, -1).Format(time.DateOnly), true
	}
	return "", false
}

func newDeliveries(task Task, queues []catalog.Queue, at time.Time, isTest bool) []Delivery {
	queueNames := make([]string, 0, len(queues))
	for _, queue := range queues {
		queueNames = append(queueNames, queue.Name)
	}
	queueLabel := strings.Join(queueNames, ", ")
	deliveries := make([]Delivery, 0, len(task.Recipients))
	for _, recipient := range task.Recipients {
		delivery := Delivery{
			ID: uuid.Must(uuid.NewV7()), TaskID: task.ID, Channel: task.Channel, Recipient: recipient,
			TaskName: task.Name, QueueName: queueLabel,
			SMSContent:      task.SMSContent,
			DSHNotification: task.DSHNotification,
			ThresholdSec:    task.ThresholdSec, IsTest: isTest, Status: DeliveryStatusPending,
			CreatedAt: at, UpdatedAt: at, NextAttemptAt: at,
		}
		if !isTest {
			delivery.UnavailableSinceAt = task.UnavailableSinceAt
		}
		deliveries = append(deliveries, delivery)
	}
	return deliveries
}
