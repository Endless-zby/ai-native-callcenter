// SPDX-License-Identifier: Apache-2.0

package scheduledtask

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

const (
	callChainCursorOverlap = time.Minute
	callChainDSHTitleLimit = 200
	callChainDSHTextLimit  = 2000
)

func (s *Service) newCallChainDeliveries(task Task, findings []CallChainFinding, at time.Time, isTest bool) []Delivery {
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
				content := callChainSMS(finding, limit, isTest)
				for _, recipient := range task.Recipients {
					deliveries = append(deliveries, callChainDelivery(task, finding, at, isTest,
						ChannelSMS, recipient, content, tasknotify.DSHNotification{}, occurredAt))
				}
			case ChannelDSHWorkbench:
				options := task.DSHNotification
				options.Title, options.Text = callChainDSHTitle(finding, isTest), callChainDSHText(finding, isTest)
				for _, recipient := range task.DSHRecipients {
					deliveries = append(deliveries, callChainDelivery(task, finding, at, isTest,
						ChannelDSHWorkbench, recipient, "", options, occurredAt))
				}
			}
		}
	}
	return deliveries
}

func callChainDelivery(task Task, finding CallChainFinding, at time.Time, isTest bool,
	channel Channel, recipient, smsContent string, dshNotification tasknotify.DSHNotification,
	occurredAt time.Time,
) Delivery {
	return Delivery{
		ID: uuid.Must(uuid.NewV7()), TaskID: task.ID, Channel: channel, Recipient: recipient,
		TaskName: task.Name, IsTest: isTest, Status: DeliveryStatusPending,
		CreatedAt: at, UpdatedAt: at, NextAttemptAt: at,
		SMSContent: smsContent, DSHNotification: dshNotification,
		CallID: finding.CallID, FromNumber: finding.FromNumber, ToNumber: finding.ToNumber,
		AnomalySeverity: finding.Severity, AnomalyCode: finding.Code,
		AnomalyTitle: finding.Title, AnomalySummary: finding.Summary,
		AnomalyOccurredAt: &occurredAt,
	}
}

func callChainSeverityLabel(severity string) string {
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

func callChainSMS(finding CallChainFinding, limit int, isTest bool) string {
	if limit <= 0 {
		limit = tasknotify.MaxSMSContentLength
	}
	prefix := "通话链路告警"
	if isTest {
		prefix = "通话链路测试"
	}
	severity := callChainSeverityLabel(finding.Severity)
	code := ""
	if finding.Code != "" {
		code = "(" + finding.Code + ")"
	}
	build := func(title, code string) string {
		return fmt.Sprintf("%s[%s] 主叫:%s 被叫:%s 通话:%s 类型:%s%s 原因:",
			prefix, severity, finding.FromNumber, finding.ToNumber, finding.CallID, title, code)
	}
	base := build(finding.Title, code)
	if fixed := base + finding.Summary; utf8.RuneCountInString(fixed) <= limit {
		return fixed
	}
	if available := limit - utf8.RuneCountInString(base); available > 0 {
		return base + clipRunes(finding.Summary, available)
	}
	base = build(finding.Title, "")
	if available := limit - utf8.RuneCountInString(base); available > 0 {
		return base + clipRunes(finding.Summary, available)
	}
	base = fmt.Sprintf("%s[%s] 主叫:%s 被叫:%s 通话:%s 类型:", prefix, severity,
		finding.FromNumber, finding.ToNumber, finding.CallID)
	if available := limit - utf8.RuneCountInString(base); available > 0 {
		title := clipRunes(finding.Title, available)
		if suffix := " 原因:"; utf8.RuneCountInString(base+title+suffix) < limit {
			used := utf8.RuneCountInString(base + title + suffix)
			return base + title + suffix + clipRunes(finding.Summary, limit-used)
		}
		return base + title
	}
	return clipRunes(base, limit)
}

func callChainDSHTitle(finding CallChainFinding, isTest bool) string {
	prefix := "通话链路告警：" + callChainSeverityLabel(finding.Severity) + " "
	if isTest {
		prefix = "通话链路监听测试："
	}
	return clipRunes(prefix+finding.Title, callChainDSHTitleLimit)
}

func callChainDSHText(finding CallChainFinding, isTest bool) string {
	var text strings.Builder
	if isTest {
		text.WriteString("这是一条通话链路监听测试通知，请忽略。\n")
	}
	fmt.Fprintf(&text, "主叫：%s\n被叫：%s\n通话ID：%s\n", finding.FromNumber, finding.ToNumber, finding.CallID)
	fmt.Fprintf(&text, "错误类型：%s %s（%s）\n", callChainSeverityLabel(finding.Severity), finding.Title, finding.Code)
	fmt.Fprintf(&text, "原因：%s\n", finding.Summary)
	fmt.Fprintf(&text, "发生时间：%s\n", finding.OccurredAt.UTC().Format(time.RFC3339))
	return clipRunes(text.String(), callChainDSHTextLimit)
}

func clipRunes(value string, limit int) string {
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
