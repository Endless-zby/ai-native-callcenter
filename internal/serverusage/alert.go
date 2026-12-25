// SPDX-License-Identifier: Apache-2.0

package serverusage

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

// AlertMetric is one server resource measured against a threshold.
type AlertMetric string

const (
	AlertMetricCPU    AlertMetric = "CPU"
	AlertMetricMemory AlertMetric = "MEMORY"
	AlertMetricDisk   AlertMetric = "DISK"
)

var alertMetrics = []AlertMetric{AlertMetricCPU, AlertMetricMemory, AlertMetricDisk}

// AlertChannel is one notification channel the alert can send through.
type AlertChannel string

const (
	AlertChannelSMS          AlertChannel = "SMS"
	AlertChannelDSHWorkbench AlertChannel = "DSH_WORKBENCH"
)

var alertChannels = []AlertChannel{AlertChannelSMS, AlertChannelDSHWorkbench}

// AlertDeliveryStatus is the outcome of one notification delivery.
type AlertDeliveryStatus string

const (
	AlertDeliveryStatusPending   AlertDeliveryStatus = "PENDING"
	AlertDeliveryStatusSending   AlertDeliveryStatus = "SENDING"
	AlertDeliveryStatusAccepted  AlertDeliveryStatus = "ACCEPTED"
	AlertDeliveryStatusFailed    AlertDeliveryStatus = "FAILED"
	AlertDeliveryStatusUnknown   AlertDeliveryStatus = "UNKNOWN"
	AlertDeliveryStatusCancelled AlertDeliveryStatus = "CANCELLED"
)

const (
	alertTestSMSText  = "服务器资源告警测试：这是一条测试通知，请忽略。"
	alertTestDSHTitle = "服务器资源告警测试"
	alertTestDSHText  = "这是一条服务器资源告警测试通知，请忽略。"
	dshTitleLimit     = 200
	dshTextLimit      = 2000
)

var (
	ErrAlertConflict    = errors.New("server usage alert config changed")
	ErrAlertRateLimited = errors.New("test notification rate limit")
	ErrNoAlertDelivery  = errors.New("no server usage alert delivery due")
)

// ValidationError names the field and rule a rejected alert config broke.
type ValidationError struct {
	Field string
	Rule  string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Rule }

// AlertConfig is the deployment's single server resource alert configuration.
type AlertConfig struct {
	Revision         int64
	IsEnabled        bool
	CPUThresholdPct  int
	MemThresholdPct  int
	DiskThresholdPct int
	Channels         []AlertChannel
	SMSRecipients    []string
	DSHRecipients    []string
	DSHNotification  tasknotify.DSHNotification
	BreachedMetrics  []AlertMetric
	LastTestAt       *time.Time
	UpdatedAt        time.Time
}

// Threshold returns the configured threshold for one metric; 0 means off.
func (c AlertConfig) Threshold(metric AlertMetric) int {
	switch metric {
	case AlertMetricCPU:
		return c.CPUThresholdPct
	case AlertMetricMemory:
		return c.MemThresholdPct
	case AlertMetricDisk:
		return c.DiskThresholdPct
	default:
		return 0
	}
}

// AlertDelivery is one notification delivery for a threshold breach or a test.
type AlertDelivery struct {
	ID                uuid.UUID
	Channel           AlertChannel
	Recipient         string
	IsTest            bool
	Status            AlertDeliveryStatus
	Attempts          int
	CreatedAt         time.Time
	UpdatedAt         time.Time
	NextAttemptAt     time.Time
	ProviderMessageID string
	LastError         string
	SMSContent        string
	DSHNotification   tasknotify.DSHNotification
	Metric            AlertMetric
	UsagePct          float64
	ThresholdPct      int
	SampledAt         *time.Time
}

// AlertStore persists the alert configuration and delivery queue.
type AlertStore interface {
	AlertConfig(context.Context) (AlertConfig, error)
	SaveAlertConfig(context.Context, AlertConfig) (AlertConfig, error)
	RecordAlertState(context.Context, int64, []AlertMetric, []AlertDelivery) error
	AlertDeliveries(context.Context) ([]AlertDelivery, error)
	EnqueueAlertTest(context.Context, int64, []AlertDelivery, time.Time) error
	ClaimAlertDelivery(context.Context, time.Time) (AlertDelivery, error)
	FinishAlertDelivery(context.Context, AlertDelivery) error
}

// AlertService evaluates thresholds after each sample and sends queued
// notifications through the same channels as the scheduled tasks.
type AlertService struct {
	store    AlertStore
	channels map[AlertChannel]tasknotify.Sender
	now      func() time.Time
}

func NewAlerts(store AlertStore, channels map[AlertChannel]tasknotify.Sender) *AlertService {
	return &AlertService{store: store, channels: channels, now: time.Now}
}

// AvailableChannels lists the channels this deployment can actually send with.
func (s *AlertService) AvailableChannels() []AlertChannel {
	available := make([]AlertChannel, 0, len(alertChannels))
	for _, channel := range alertChannels {
		if s.channels[channel] != nil {
			available = append(available, channel)
		}
	}
	return available
}

// Config returns the stored alert configuration.
func (s *AlertService) Config(ctx context.Context) (AlertConfig, error) {
	return s.store.AlertConfig(ctx)
}

// SaveConfig validates and stores the configuration, resetting the breached
// state and cancelling pending non-test deliveries.
func (s *AlertService) SaveConfig(ctx context.Context, cfg AlertConfig) (AlertConfig, error) {
	if err := s.validate(&cfg); err != nil {
		return AlertConfig{}, err
	}
	return s.store.SaveAlertConfig(ctx, cfg)
}

// Deliveries lists the most recent alert deliveries, newest first.
func (s *AlertService) Deliveries(ctx context.Context) ([]AlertDelivery, error) {
	return s.store.AlertDeliveries(ctx)
}

// Test enqueues one synthetic notification per configured channel and
// recipient. It works while alerts are disabled and is rate limited.
func (s *AlertService) Test(ctx context.Context) ([]AlertDelivery, error) {
	cfg, err := s.store.AlertConfig(ctx)
	if err != nil {
		return nil, err
	}
	if len(cfg.Channels) == 0 {
		return nil, &ValidationError{Field: "channels", Rule: "INVALID_CHANNEL"}
	}
	for _, channel := range cfg.Channels {
		if s.channels[channel] == nil {
			return nil, &ValidationError{Field: "channels", Rule: "CHANNEL_NOT_CONFIGURED"}
		}
	}
	if slices.Contains(cfg.Channels, AlertChannelDSHWorkbench) && !cfg.DSHNotification.IsChannelCodeValid() {
		return nil, &ValidationError{Field: "dshNotification", Rule: "INVALID_DSH_CHANNEL"}
	}
	now := s.now().UTC()
	deliveries := s.testDeliveries(cfg, now)
	if err := s.store.EnqueueAlertTest(ctx, cfg.Revision, deliveries, now); err != nil {
		return nil, err
	}
	return deliveries, nil
}

// Evaluate compares one sample with the configured thresholds and enqueues
// notifications for every metric that has newly crossed its threshold. A
// metric alerts once per crossing: it alerts again only after a sample below
// the threshold clears the breached state.
func (s *AlertService) Evaluate(ctx context.Context, sample Sample) error {
	for attempt := 0; attempt < 3; attempt++ {
		cfg, err := s.store.AlertConfig(ctx)
		if err != nil {
			return err
		}
		if !cfg.IsEnabled {
			return nil
		}
		breached, newly := evaluateThresholds(cfg, sample)
		if len(newly) == 0 && metricSetEqual(breached, cfg.BreachedMetrics) {
			return nil
		}
		now := s.now().UTC()
		deliveries := s.newDeliveries(cfg, newly, sample, now)
		err = s.store.RecordAlertState(ctx, cfg.Revision, breached, deliveries)
		if errors.Is(err, ErrAlertConflict) {
			continue
		}
		return err
	}
	return ErrAlertConflict
}

func evaluateThresholds(cfg AlertConfig, sample Sample) (breached, newly []AlertMetric) {
	breached = make([]AlertMetric, 0, len(alertMetrics))
	for _, metric := range alertMetrics {
		threshold := cfg.Threshold(metric)
		usage := metricUsage(sample, metric)
		if threshold <= 0 || usage < float64(threshold) {
			continue
		}
		breached = append(breached, metric)
		if !slices.Contains(cfg.BreachedMetrics, metric) {
			newly = append(newly, metric)
		}
	}
	return breached, newly
}

func metricUsage(sample Sample, metric AlertMetric) float64 {
	switch metric {
	case AlertMetricCPU:
		return sample.CPUUsagePct
	case AlertMetricMemory:
		return sample.MemoryUsagePct
	case AlertMetricDisk:
		return sample.DiskUsagePct
	default:
		return 0
	}
}

func metricSetEqual(first, second []AlertMetric) bool {
	if len(first) != len(second) {
		return false
	}
	for _, metric := range first {
		if !slices.Contains(second, metric) {
			return false
		}
	}
	return true
}

func metricLabel(metric AlertMetric) string {
	switch metric {
	case AlertMetricCPU:
		return "CPU 使用率"
	case AlertMetricMemory:
		return "内存使用率"
	case AlertMetricDisk:
		return "磁盘使用率"
	default:
		return string(metric)
	}
}

func (s *AlertService) smsLimit() int {
	limit := tasknotify.MaxSMSContentLength
	if sender, ok := s.channels[AlertChannelSMS].(*tasknotify.SMS); ok {
		limit = sender.MaxContentRunes()
	}
	if limit <= 0 {
		return tasknotify.MaxSMSContentLength
	}
	return limit
}

func (s *AlertService) newDeliveries(cfg AlertConfig, metrics []AlertMetric, sample Sample, at time.Time) []AlertDelivery {
	if len(metrics) == 0 || len(cfg.Channels) == 0 {
		return nil
	}
	deliveries := make([]AlertDelivery, 0, len(metrics)*len(cfg.Channels))
	sampledAt := sample.SampledAt.UTC()
	for _, metric := range metrics {
		usage := round2(metricUsage(sample, metric))
		threshold := cfg.Threshold(metric)
		for _, channel := range cfg.Channels {
			switch channel {
			case AlertChannelSMS:
				content := alertSMS(metric, usage, threshold, s.smsLimit())
				for _, recipient := range cfg.SMSRecipients {
					deliveries = append(deliveries, alertDelivery(at, false,
						AlertChannelSMS, recipient, content, tasknotify.DSHNotification{},
						metric, usage, threshold, &sampledAt))
				}
			case AlertChannelDSHWorkbench:
				options := cfg.DSHNotification
				options.Title, options.Text = alertDSHTitle(metric), alertDSHText(metric, usage, threshold, sampledAt)
				for _, recipient := range cfg.DSHRecipients {
					deliveries = append(deliveries, alertDelivery(at, false,
						AlertChannelDSHWorkbench, recipient, "", options,
						metric, usage, threshold, &sampledAt))
				}
			}
		}
	}
	return deliveries
}

func (s *AlertService) testDeliveries(cfg AlertConfig, at time.Time) []AlertDelivery {
	deliveries := make([]AlertDelivery, 0, len(cfg.Channels))
	for _, channel := range cfg.Channels {
		switch channel {
		case AlertChannelSMS:
			content := cutRunes(alertTestSMSText, s.smsLimit())
			for _, recipient := range cfg.SMSRecipients {
				deliveries = append(deliveries, alertDelivery(at, true,
					AlertChannelSMS, recipient, content, tasknotify.DSHNotification{},
					"", 0, 0, nil))
			}
		case AlertChannelDSHWorkbench:
			options := cfg.DSHNotification
			options.Title, options.Text = alertTestDSHTitle, cutRunes(alertTestDSHText, dshTextLimit)
			for _, recipient := range cfg.DSHRecipients {
				deliveries = append(deliveries, alertDelivery(at, true,
					AlertChannelDSHWorkbench, recipient, "", options,
					"", 0, 0, nil))
			}
		}
	}
	return deliveries
}

func alertDelivery(
	at time.Time, isTest bool, channel AlertChannel, recipient, smsContent string,
	dshNotification tasknotify.DSHNotification,
	metric AlertMetric, usagePct float64, thresholdPct int, sampledAt *time.Time,
) AlertDelivery {
	return AlertDelivery{
		ID: uuid.Must(uuid.NewV7()), Channel: channel, Recipient: recipient, IsTest: isTest,
		Status: AlertDeliveryStatusPending, CreatedAt: at, UpdatedAt: at, NextAttemptAt: at,
		SMSContent: smsContent, DSHNotification: dshNotification,
		Metric: metric, UsagePct: usagePct, ThresholdPct: thresholdPct, SampledAt: sampledAt,
	}
}

func alertSMS(metric AlertMetric, usagePct float64, thresholdPct, limit int) string {
	content := fmt.Sprintf("服务器资源告警：%s %.2f%% 已达到阈值 %d%%，请及时处理。",
		metricLabel(metric), usagePct, thresholdPct)
	return cutRunes(content, limit)
}

func alertDSHTitle(metric AlertMetric) string {
	return cutRunes(fmt.Sprintf("服务器资源告警：%s达到阈值", metricLabel(metric)), dshTitleLimit)
}

func alertDSHText(metric AlertMetric, usagePct float64, thresholdPct int, sampledAt time.Time) string {
	var text strings.Builder
	text.WriteString("服务器资源使用率已超过阈值，请及时处理。\n")
	fmt.Fprintf(&text, "指标：%s\n", metricLabel(metric))
	fmt.Fprintf(&text, "当前值：%.2f%%\n", usagePct)
	fmt.Fprintf(&text, "阈值：%d%%\n", thresholdPct)
	fmt.Fprintf(&text, "采样时间：%s\n", sampledAt.UTC().Format(time.RFC3339))
	return cutRunes(text.String(), dshTextLimit)
}

var alertMobile = regexp.MustCompile(`^1[3-9][0-9]{9}$`)

func (s *AlertService) validate(cfg *AlertConfig) error {
	if cfg.CPUThresholdPct < 0 || cfg.CPUThresholdPct > 100 {
		return &ValidationError{Field: "cpuThresholdPct", Rule: "OUT_OF_RANGE"}
	}
	if cfg.MemThresholdPct < 0 || cfg.MemThresholdPct > 100 {
		return &ValidationError{Field: "memoryThresholdPct", Rule: "OUT_OF_RANGE"}
	}
	if cfg.DiskThresholdPct < 0 || cfg.DiskThresholdPct > 100 {
		return &ValidationError{Field: "diskThresholdPct", Rule: "OUT_OF_RANGE"}
	}
	if cfg.IsEnabled && cfg.CPUThresholdPct == 0 && cfg.MemThresholdPct == 0 && cfg.DiskThresholdPct == 0 {
		return &ValidationError{Field: "thresholds", Rule: "THRESHOLD_REQUIRED"}
	}

	ordered := make([]AlertChannel, 0, 2)
	for _, channel := range cfg.Channels {
		if channel != AlertChannelSMS && channel != AlertChannelDSHWorkbench {
			return &ValidationError{Field: "channels", Rule: "INVALID_CHANNEL"}
		}
		if !slices.Contains(ordered, channel) {
			ordered = append(ordered, channel)
		}
	}
	ordered = orderedAlertChannels(ordered)
	if len(ordered) == 0 {
		return &ValidationError{Field: "channels", Rule: "INVALID_CHANNEL"}
	}
	cfg.Channels = ordered

	hasSMS := slices.Contains(ordered, AlertChannelSMS)
	hasDSH := slices.Contains(ordered, AlertChannelDSHWorkbench)
	if hasSMS {
		recipients, err := normalizeAlertRecipients(cfg.SMSRecipients, "smsRecipients")
		if err != nil {
			return err
		}
		cfg.SMSRecipients = recipients
	} else {
		if len(cfg.SMSRecipients) != 0 {
			return &ValidationError{Field: "smsRecipients", Rule: "INVALID_RECIPIENTS"}
		}
		cfg.SMSRecipients = nil
	}
	if hasDSH {
		recipients, err := normalizeAlertRecipients(cfg.DSHRecipients, "dshRecipients")
		if err != nil {
			return err
		}
		cfg.DSHRecipients = recipients
		cfg.DSHNotification.Title, cfg.DSHNotification.Text = "", ""
		if err := validateAlertDSHNotification(cfg); err != nil {
			return err
		}
	} else {
		if len(cfg.DSHRecipients) != 0 {
			return &ValidationError{Field: "dshRecipients", Rule: "INVALID_RECIPIENTS"}
		}
		cfg.DSHRecipients = nil
		cfg.DSHNotification = tasknotify.DSHNotification{}
	}
	if cfg.IsEnabled {
		for _, channel := range cfg.Channels {
			if s.channels[channel] == nil {
				return &ValidationError{Field: "channels", Rule: "CHANNEL_NOT_CONFIGURED"}
			}
		}
	}
	return nil
}

func orderedAlertChannels(channels []AlertChannel) []AlertChannel {
	ordered := make([]AlertChannel, 0, len(channels))
	for _, channel := range alertChannels {
		if slices.Contains(channels, channel) {
			ordered = append(ordered, channel)
		}
	}
	return ordered
}

func normalizeAlertRecipients(recipients []string, field string) ([]string, error) {
	if len(recipients) < 1 || len(recipients) > 10 {
		return nil, &ValidationError{Field: field, Rule: "OUT_OF_RANGE"}
	}
	seen := make(map[string]bool, len(recipients))
	normalized := make([]string, len(recipients))
	for index, recipient := range recipients {
		recipient = strings.TrimSpace(recipient)
		if field == "smsRecipients" {
			recipient = strings.TrimSpace(strings.TrimPrefix(recipient, "+86"))
			if !alertMobile.MatchString(recipient) {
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

func validateAlertDSHNotification(cfg *AlertConfig) error {
	options := &cfg.DSHNotification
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
	if options.TargetType == tasknotify.DSHTargetAll && (len(cfg.DSHRecipients) != 1 || cfg.DSHRecipients[0] != "ALL") {
		return &ValidationError{Field: "dshRecipients", Rule: "INVALID_RECIPIENTS"}
	}
	if options.TargetType == tasknotify.DSHTargetUser {
		for _, recipient := range cfg.DSHRecipients {
			if _, err := options.UserID(strings.TrimSpace(recipient)); err != nil {
				return &ValidationError{Field: "dshRecipients", Rule: "INVALID_DSH_UID"}
			}
		}
	}
	return nil
}

func cutRunes(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	if limit == 1 {
		return "…"
	}
	return string(runes[:limit-1]) + "…"
}
