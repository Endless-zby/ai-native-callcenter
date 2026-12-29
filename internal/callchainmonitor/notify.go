// SPDX-License-Identifier: Apache-2.0

package callchainmonitor

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

const (
	scanCursorOverlap = time.Minute
	dshTitleLimit     = 200
	dshTextLimit      = 2000
	occurredAtLayout  = "2006-01-02 15:04:05"
)

// displayLocation is the time zone a notification shows occurrence times in:
// the operators read them in local time, not UTC.
var displayLocation = func() *time.Location {
	if location, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		return location
	}
	return time.FixedZone("CST", 8*60*60)
}()

func occurredAtLabel(at time.Time) string {
	if at.IsZero() {
		return "—"
	}
	return at.In(displayLocation).Format(occurredAtLayout)
}

func callTimeLabel(finding Finding) string {
	if !finding.CallStartedAt.IsZero() {
		return occurredAtLabel(finding.CallStartedAt)
	}
	return occurredAtLabel(finding.OccurredAt)
}

func (s *Service) newDeliveries(task Task, findings []Finding, at time.Time, isTest bool) []Delivery {
	if len(findings) == 0 {
		return nil
	}
	deliveries := make([]Delivery, 0, len(findings))
	for _, finding := range findings {
		occurredAt := finding.OccurredAt
		for _, channel := range task.Channels {
			switch channel {
			case ChannelSMS:
				limit := tasknotify.MaxSMSContentLength
				if sms, ok := s.channels[ChannelSMS].(*tasknotify.SMS); ok {
					limit = sms.MaxContentRunes()
				}
				content := alertSMS(finding, limit, isTest)
				for _, recipient := range task.SMSRecipients {
					deliveries = append(deliveries, alertDelivery(task, finding, at, isTest,
						ChannelSMS, recipient, content, tasknotify.DSHNotification{}, occurredAt))
				}
			case ChannelDSHWorkbench:
				options := task.DSHNotification
				options.Title, options.Text = alertDSHTitle(finding, isTest), alertDSHText(finding, isTest)
				for _, recipient := range task.DSHRecipients {
					deliveries = append(deliveries, alertDelivery(task, finding, at, isTest,
						ChannelDSHWorkbench, recipient, "", options, occurredAt))
				}
			}
		}
	}
	return deliveries
}

func alertDelivery(task Task, finding Finding, at time.Time, isTest bool,
	channel Channel, recipient, smsContent string, dshNotification tasknotify.DSHNotification,
	occurredAt time.Time,
) Delivery {
	return Delivery{
		ID: uuid.Must(uuid.NewV7()), TaskID: task.ID, Channel: channel, Recipient: recipient,
		IsTest: isTest, Status: DeliveryStatusPending,
		CreatedAt: at, UpdatedAt: at, NextAttemptAt: at,
		SMSContent: smsContent, DSHNotification: dshNotification,
		CallID: finding.CallID, FromNumber: finding.FromNumber, ToNumber: finding.ToNumber,
		AnomalySeverity: finding.Severity, AnomalyCode: finding.Code,
		AnomalyTitle: finding.Title, AnomalySummary: finding.Summary,
		AnomalyOccurredAt: &occurredAt,
	}
}

func severityLabel(severity string) string {
	switch severity {
	case "WARN":
		return "警告"
	case "ERROR":
		return "错误"
	case "CRITICAL":
		return "严重"
	default:
		return severity
	}
}

func alertSMS(finding Finding, limit int, isTest bool) string {
	if limit <= 0 {
		limit = tasknotify.MaxSMSContentLength
	}
	prefix := "通话链路告警"
	if isTest {
		prefix = "通话链路测试"
	}
	severity := severityLabel(finding.Severity)
	callTime := callTimeLabel(finding)
	code := ""
	if finding.Code != "" {
		code = "(" + finding.Code + ")"
	}
	build := func(title, code string) string {
		return fmt.Sprintf("%s[%s] 通话时间:%s 主叫:%s 被叫:%s 通话:%s 类型:%s%s 原因:",
			prefix, severity, callTime, finding.FromNumber, finding.ToNumber, finding.CallID, title, code)
	}
	base := build(finding.Title, code)
	if full := base + finding.Summary; utf8.RuneCountInString(full) <= limit {
		return full
	}
	if available := limit - utf8.RuneCountInString(base); available > 0 {
		return base + cutRunes(finding.Summary, available)
	}
	base = build(finding.Title, "")
	if available := limit - utf8.RuneCountInString(base); available > 0 {
		return base + cutRunes(finding.Summary, available)
	}
	base = fmt.Sprintf("%s[%s] 通话时间:%s 主叫:%s 被叫:%s 通话:%s 类型:", prefix, severity,
		callTime, finding.FromNumber, finding.ToNumber, finding.CallID)
	if available := limit - utf8.RuneCountInString(base); available > 0 {
		title := cutRunes(finding.Title, available)
		if suffix := " 原因:"; utf8.RuneCountInString(base+title+suffix) < limit {
			used := utf8.RuneCountInString(base + title + suffix)
			return base + title + suffix + cutRunes(finding.Summary, limit-used)
		}
		return base + title
	}
	return cutRunes(base, limit)
}

func alertDSHTitle(finding Finding, isTest bool) string {
	prefix := "通话链路告警：" + severityLabel(finding.Severity) + " "
	if isTest {
		prefix = "通话链路监听测试："
	}
	return cutRunes(prefix+finding.Title, dshTitleLimit)
}

func alertDSHText(finding Finding, isTest bool) string {
	var text strings.Builder
	if isTest {
		text.WriteString("这是一条通话链路监听测试通知，请忽略。\n")
	}
	fmt.Fprintf(&text, "主叫：%s\n被叫：%s\n通话ID：%s\n", finding.FromNumber, finding.ToNumber, finding.CallID)
	fmt.Fprintf(&text, "错误类型：%s %s（%s）\n", severityLabel(finding.Severity), finding.Title, finding.Code)
	fmt.Fprintf(&text, "原因：%s\n", finding.Summary)
	fmt.Fprintf(&text, "通话时间：%s\n", callTimeLabel(finding))
	return cutRunes(text.String(), dshTextLimit)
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
