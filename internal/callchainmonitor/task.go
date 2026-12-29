// SPDX-License-Identifier: Apache-2.0

// Package callchainmonitor watches the call-chain read model for anomalies and
// notifies configured recipients. It is independent of agent, bot and queue
// monitoring: a task here has no flow, queue, threshold or daily window.
package callchainmonitor

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/callchain"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

const (
	DefaultScanIntervalSec = 300
	MinScanIntervalSec     = 60
	MaxScanIntervalSec     = 86400
)

type Channel string

const (
	ChannelSMS          Channel = "SMS"
	ChannelDSHWorkbench Channel = "DSH_WORKBENCH"
)

type Status string

const (
	StatusDisabled Status = "DISABLED"
	StatusActive   Status = "ACTIVE"
)

type DeliveryStatus string

const (
	DeliveryStatusPending   DeliveryStatus = "PENDING"
	DeliveryStatusSending   DeliveryStatus = "SENDING"
	DeliveryStatusAccepted  DeliveryStatus = "ACCEPTED"
	DeliveryStatusFailed    DeliveryStatus = "FAILED"
	DeliveryStatusUnknown   DeliveryStatus = "UNKNOWN"
	DeliveryStatusCancelled DeliveryStatus = "CANCELLED"
)

var (
	ErrNotFound    = errors.New("call-chain monitor task not found")
	ErrConflict    = errors.New("call-chain monitor task changed")
	ErrRateLimited = errors.New("test notification rate limit")
	ErrNoDelivery  = errors.New("no call-chain monitor delivery due")
)

type ValidationError struct {
	Field string
	Rule  string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Rule }

// Task is one call-chain monitor. It deliberately has no bot, queue, flow,
// threshold or window fields.
type Task struct {
	ID              uuid.UUID
	Revision        int64
	Name            string
	IsEnabled       bool
	Status          Status
	ScanIntervalSec int
	Channels        []Channel
	AnomalyCodes    []string
	SMSRecipients   []string
	DSHRecipients   []string
	DSHNotification tasknotify.DSHNotification
	LastScannedAt   *time.Time
	ScanCursorAt    *time.Time
}

type Finding struct {
	CallID     uuid.UUID
	FromNumber string
	ToNumber   string
	Severity   string
	Code       string
	Title      string
	Summary    string
	OccurredAt time.Time
	// CallStartedAt is when the call began; notifications show it as the call time.
	CallStartedAt time.Time
}

type Delivery struct {
	ID                uuid.UUID
	TaskID            uuid.UUID
	Channel           Channel
	Recipient         string
	IsTest            bool
	Status            DeliveryStatus
	Attempts          int
	CreatedAt         time.Time
	UpdatedAt         time.Time
	NextAttemptAt     time.Time
	ProviderMessageID string
	SMSContent        string
	DSHNotification   tasknotify.DSHNotification
	CallID            uuid.UUID
	FromNumber        string
	ToNumber          string
	AnomalySeverity   string
	AnomalyCode       string
	AnomalyTitle      string
	AnomalySummary    string
	AnomalyOccurredAt *time.Time
	LastError         string
}

type Store interface {
	List(context.Context) ([]Task, error)
	Create(context.Context, Task) (Task, error)
	Update(context.Context, Task) (Task, error)
	Delete(context.Context, uuid.UUID) error
	Deliveries(context.Context, uuid.UUID) ([]Delivery, error)
	EnqueueTest(context.Context, uuid.UUID, int64, []Delivery, time.Time) error
	Claim(context.Context, time.Time) (Delivery, error)
	Finish(context.Context, Delivery) error
	Scan(context.Context, Task, time.Time, time.Time, func([]Finding) []Delivery) (Task, error)
}

type Service struct {
	store    Store
	channels map[Channel]tasknotify.Sender
}

func New(store Store, channels map[Channel]tasknotify.Sender) *Service {
	return &Service{store: store, channels: channels}
}

func (s *Service) List(ctx context.Context) ([]Task, error) { return s.store.List(ctx) }

func (s *Service) Channels() []Channel {
	configured := make([]Channel, 0, 2)
	for _, channel := range []Channel{ChannelSMS, ChannelDSHWorkbench} {
		if s.channels[channel] != nil {
			configured = append(configured, channel)
		}
	}
	return configured
}

// AnomalyCodes returns every catalog code that can trigger a notification.
func (s *Service) AnomalyCodes() []string {
	definitions := callchain.Definitions()
	codes := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		if isAlertSeverity(definition.Severity) {
			codes = append(codes, definition.Code)
		}
	}
	return codes
}

func isAlertSeverity(severity string) bool {
	return severity == callchain.SeverityWarn || severity == callchain.SeverityError ||
		severity == callchain.SeverityCritical
}

func (s *Service) Create(ctx context.Context, task Task) (Task, error) {
	task.ID = uuid.Must(uuid.NewV7())
	if err := s.validate(&task); err != nil {
		return Task{}, err
	}
	if task.IsEnabled {
		now := time.Now().UTC()
		task.LastScannedAt, task.ScanCursorAt = &now, &now
	}
	return s.store.Create(ctx, task)
}

func (s *Service) Update(ctx context.Context, task Task) (Task, error) {
	if err := s.validate(&task); err != nil {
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
	for _, channel := range task.Channels {
		if s.channels[channel] == nil {
			return nil, &ValidationError{Field: "channels", Rule: "CHANNEL_NOT_CONFIGURED"}
		}
	}
	now := time.Now().UTC()
	deliveries := s.newDeliveries(task, []Finding{{
		CallID: uuid.Must(uuid.NewV7()), FromNumber: "13800000000", ToNumber: "95001",
		Severity: "WARN", Code: "TEST_NOTIFICATION", Title: "测试通知",
		Summary: "这是一条测试通知，请忽略。", OccurredAt: now,
	}}, now, true)
	if err := s.store.EnqueueTest(ctx, id, task.Revision, deliveries, now); err != nil {
		return nil, err
	}
	return deliveries, nil
}

var mobile = regexp.MustCompile(`^1[3-9][0-9]{9}$`)

func (s *Service) validate(task *Task) error {
	task.Name = strings.TrimSpace(task.Name)
	if task.Name == "" || utf8.RuneCountInString(task.Name) > 80 || strings.ContainsRune(task.Name, 0) {
		return &ValidationError{Field: "name", Rule: "INVALID_NAME"}
	}
	if task.ScanIntervalSec == 0 {
		task.ScanIntervalSec = DefaultScanIntervalSec
	}
	if task.ScanIntervalSec < MinScanIntervalSec || task.ScanIntervalSec > MaxScanIntervalSec {
		return &ValidationError{Field: "scanIntervalSec", Rule: "OUT_OF_RANGE"}
	}
	ordered := make([]Channel, 0, 2)
	for _, channel := range task.Channels {
		if channel != ChannelSMS && channel != ChannelDSHWorkbench {
			return &ValidationError{Field: "channels", Rule: "INVALID_CHANNEL"}
		}
		if !slices.Contains(ordered, channel) {
			ordered = append(ordered, channel)
		}
	}
	ordered = orderedChannels(ordered)
	if len(ordered) == 0 {
		return &ValidationError{Field: "channels", Rule: "INVALID_CHANNEL"}
	}
	task.Channels = ordered

	if len(task.AnomalyCodes) > 100 {
		return &ValidationError{Field: "anomalyCodes", Rule: "OUT_OF_RANGE"}
	}
	known := make(map[string]bool)
	for _, code := range s.AnomalyCodes() {
		known[code] = true
	}
	normalizedCodes := make([]string, 0, len(task.AnomalyCodes))
	for _, code := range task.AnomalyCodes {
		code = strings.TrimSpace(code)
		if !known[code] {
			return &ValidationError{Field: "anomalyCodes", Rule: "INVALID_ANOMALY_CODE"}
		}
		if !slices.Contains(normalizedCodes, code) {
			normalizedCodes = append(normalizedCodes, code)
		}
	}
	slices.Sort(normalizedCodes)
	if len(normalizedCodes) == 0 {
		normalizedCodes = nil
	}
	task.AnomalyCodes = normalizedCodes

	hasSMS := slices.Contains(ordered, ChannelSMS)
	hasDSH := slices.Contains(ordered, ChannelDSHWorkbench)
	if hasSMS {
		recipients, err := normalizeRecipients(task.SMSRecipients, "smsRecipients")
		if err != nil {
			return err
		}
		task.SMSRecipients = recipients
	} else {
		if len(task.SMSRecipients) != 0 {
			return &ValidationError{Field: "smsRecipients", Rule: "INVALID_RECIPIENTS"}
		}
		task.SMSRecipients = nil
	}
	if hasDSH {
		recipients, err := normalizeRecipients(task.DSHRecipients, "dshRecipients")
		if err != nil {
			return err
		}
		task.DSHRecipients = recipients
		task.DSHNotification.Title, task.DSHNotification.Text = "", ""
		if err := validateDSHNotification(task); err != nil {
			return err
		}
	} else {
		if len(task.DSHRecipients) != 0 {
			return &ValidationError{Field: "dshRecipients", Rule: "INVALID_RECIPIENTS"}
		}
		task.DSHRecipients = nil
		task.DSHNotification = tasknotify.DSHNotification{}
	}
	if task.IsEnabled {
		for _, channel := range task.Channels {
			if s.channels[channel] == nil {
				return &ValidationError{Field: "channels", Rule: "CHANNEL_NOT_CONFIGURED"}
			}
		}
	}
	task.Status = StatusDisabled
	if task.IsEnabled {
		task.Status = StatusActive
	}
	return nil
}

func orderedChannels(channels []Channel) []Channel {
	ordered := make([]Channel, 0, len(channels))
	for _, channel := range []Channel{ChannelSMS, ChannelDSHWorkbench} {
		if slices.Contains(channels, channel) {
			ordered = append(ordered, channel)
		}
	}
	return ordered
}

func normalizeRecipients(recipients []string, field string) ([]string, error) {
	if len(recipients) < 1 || len(recipients) > 10 {
		return nil, &ValidationError{Field: field, Rule: "OUT_OF_RANGE"}
	}
	seen := make(map[string]bool, len(recipients))
	normalized := make([]string, len(recipients))
	for index, recipient := range recipients {
		recipient = strings.TrimSpace(recipient)
		if field == "smsRecipients" {
			recipient = strings.TrimPrefix(recipient, "+86")
			if !mobile.MatchString(recipient) {
				return nil, &ValidationError{Field: field, Rule: "INVALID_MOBILE_NUMBER"}
			}
		}
		if recipient == "" || utf8.RuneCountInString(recipient) > 120 || strings.ContainsRune(recipient, 0) || seen[recipient] {
			return nil, &ValidationError{Field: field, Rule: "INVALID_RECIPIENTS"}
		}
		normalized[index], seen[recipient] = recipient, true
	}
	return normalized, nil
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
	if options.TargetType != tasknotify.DSHTargetUser && options.TargetType != tasknotify.DSHTargetDepartment && options.TargetType != tasknotify.DSHTargetAll ||
		strings.ContainsRune(options.Title, 0) || strings.ContainsRune(options.Text, 0) {
		return &ValidationError{Field: "dshNotification", Rule: "INVALID_DSH_NOTIFICATION"}
	}
	if options.TargetType == tasknotify.DSHTargetAll && (len(task.DSHRecipients) != 1 || task.DSHRecipients[0] != "ALL") {
		return &ValidationError{Field: "dshRecipients", Rule: "INVALID_RECIPIENTS"}
	}
	if options.TargetType == tasknotify.DSHTargetUser {
		for _, recipient := range task.DSHRecipients {
			if _, err := options.UserID(strings.TrimSpace(recipient)); err != nil {
				return &ValidationError{Field: "dshRecipients", Rule: "INVALID_DSH_UID"}
			}
		}
	}
	return nil
}
