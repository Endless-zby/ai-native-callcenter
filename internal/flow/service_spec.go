// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ServiceConfig opts a flow into stateful, locally evaluated service intake.
// All hotel-specific rules belong to the published flow, never to the process.
type ServiceConfig struct {
	Timezone string                       `json:"timezone"`
	Services map[string]ServiceDefinition `json:"services"`
}

type ServiceDefinition struct {
	WithdrawPattern  string                   `json:"withdrawPattern,omitempty"`
	UnresolvedReply  Text                     `json:"unresolvedReply,omitempty"`
	OnUnavailable    string                   `json:"onUnavailable,omitempty"`
	RequestPattern   string                   `json:"requestPattern"`
	Name             Text                     `json:"name"`
	MatchPattern     string                   `json:"matchPattern"`
	DefaultOption    string                   `json:"defaultOption"`
	Fields           []ServiceField           `json:"fields"`
	Options          map[string]ServiceOption `json:"options"`
	UnavailableReply Text                     `json:"unavailableReply"`
	SuccessReply     Text                     `json:"successReply"`
	FollowupReply    Text                     `json:"followupReply,omitempty"`
	// Reservation records an application, not a confirmed reservation.
	IsReservation     bool   `json:"isReservation,omitempty"`
	NewRequestPattern string `json:"newRequestPattern,omitempty"`
}

type ServiceField struct {
	Name string `json:"name"`
	// Kind is TEXT, LOCAL_TIME or QUANTITY. Values must quote caller words.
	Kind       string `json:"kind"`
	IsRequired bool   `json:"isRequired,omitempty"`
	IsNote     bool   `json:"isNote,omitempty"`
	Label      Text   `json:"label"`
	Question   Text   `json:"question"`
}

type ServiceOption struct {
	Name Text `json:"name"`
	// IntentPattern is matched against actual caller words, not tool arguments.
	IntentPattern string `json:"intentPattern,omitempty"`
	// AfterQuotePattern applies only after this tool returned a quote for the service.
	AfterQuotePattern string          `json:"afterQuotePattern,omitempty"`
	Windows           []ServiceWindow `json:"windows,omitempty"`
	Quote             Text            `json:"quote,omitempty"`
	Quotes            []ServiceQuote  `json:"quotes,omitempty"`
	IsConsentRequired bool            `json:"isConsentRequired,omitempty"`
	FeeNote           Text            `json:"feeNote,omitempty"`
	IsFollowupAllowed bool            `json:"isFollowupAllowed,omitempty"`
	FollowupLabel     Text            `json:"followupLabel,omitempty"`
}

type ServiceWindow struct {
	Field string `json:"field"`
	Start string `json:"start"`
	End   string `json:"end"`
}

type ServiceQuote struct {
	Field string   `json:"field"`
	Op    Operator `json:"op"`
	Value string   `json:"value"`
	Reply Text     `json:"reply"`
}

func clockMinute(value string) (int, error) {
	if len(value) != 5 || value[2] != ':' {
		return 0, fmt.Errorf("want HH:MM")
	}
	h, e1 := strconv.Atoi(value[:2])
	m, e2 := strconv.Atoi(value[3:])
	if e1 != nil || e2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, fmt.Errorf("invalid local time")
	}
	return h*60 + m, nil
}

func (c *ServiceConfig) validate() error {
	if c == nil {
		return fmt.Errorf("needs service configuration")
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil || c.Timezone == "" {
		return fmt.Errorf("needs an IANA timezone")
	}
	if len(c.Services) == 0 || len(c.Services) > 20 {
		return fmt.Errorf("needs 1 to 20 services")
	}
	for id, d := range c.Services {
		if d.OnUnavailable != "" && !slices.Contains([]string{"ASK_TRANSFER", "TRANSFER_REQUIRED", "REFUSED", "ASK_CHANGE"}, d.OnUnavailable) {
			return fmt.Errorf("service %q has an invalid onUnavailable action", id)
		}
		if !slotNamePattern.MatchString(id) || d.Name.IsEmpty() || d.MatchPattern == "" || d.RequestPattern == "" {
			return fmt.Errorf("service %q needs an identifier, name and matchPattern", id)
		}
		for _, p := range []string{d.MatchPattern, d.NewRequestPattern, d.RequestPattern, d.WithdrawPattern} {
			if p != "" {
				if _, err := regexp.Compile(p); err != nil {
					return fmt.Errorf("service %q: invalid pattern", id)
				}
			}
		}
		if _, ok := d.Options[d.DefaultOption]; !ok {
			return fmt.Errorf("service %q needs a valid defaultOption", id)
		}
		if len(d.Options) == 0 || len(d.Options) > 10 || len(d.Fields) > 20 {
			return fmt.Errorf("service %q exceeds field or option limits", id)
		}
		fields := map[string]string{}
		for _, f := range d.Fields {
			if !slotNamePattern.MatchString(f.Name) || fields[f.Name] != "" || !slices.Contains([]string{"TEXT", "LOCAL_TIME", "QUANTITY"}, f.Kind) {
				return fmt.Errorf("service %q has an invalid or duplicate field %q", id, f.Name)
			}
			if f.Label.IsEmpty() || f.Question.IsEmpty() {
				return fmt.Errorf("service %q field %q needs label and question", id, f.Name)
			}
			fields[f.Name] = f.Kind
		}
		if d.UnavailableReply.IsEmpty() || d.SuccessReply.IsEmpty() {
			return fmt.Errorf("service %q needs unavailableReply and successReply", id)
		}
		for option, o := range d.Options {
			if !slotNamePattern.MatchString(option) || o.Name.IsEmpty() {
				return fmt.Errorf("service %q has an invalid option", id)
			}
			if option != d.DefaultOption && o.IntentPattern == "" && o.AfterQuotePattern == "" {
				return fmt.Errorf("service %q option %q needs an intent pattern", id, option)
			}
			for _, p := range []string{o.IntentPattern, o.AfterQuotePattern} {
				if p != "" {
					if _, err := regexp.Compile(p); err != nil {
						return fmt.Errorf("service %q option %q has an invalid pattern", id, option)
					}
				}
			}
			if o.Quote.IsEmpty() && len(o.Quotes) == 0 {
				return fmt.Errorf("service %q option %q needs a quote", id, option)
			}
			if o.IsConsentRequired && o.FeeNote.IsEmpty() {
				return fmt.Errorf("service %q option %q needs feeNote", id, option)
			}
			if o.IsFollowupAllowed && (o.FollowupLabel.IsEmpty() || d.FollowupReply.IsEmpty()) {
				return fmt.Errorf("service %q option %q needs followup wording", id, option)
			}
			for _, w := range o.Windows {
				if fields[w.Field] != "LOCAL_TIME" {
					return fmt.Errorf("service %q window needs a LOCAL_TIME field", id)
				}
				a, e1 := clockMinute(w.Start)
				b, e2 := clockMinute(w.End)
				if e1 != nil || e2 != nil || a == b {
					return fmt.Errorf("service %q window has invalid hours", id)
				}
			}
			for _, q := range o.Quotes {
				if fields[q.Field] != "LOCAL_TIME" || !slices.Contains([]Operator{OpLessThan, OpLessThanOrEqual, OpGreaterThan, OpGreaterThanOrEqual, OpEqual}, q.Op) {
					return fmt.Errorf("service %q quote has an invalid condition", id)
				}
				if _, err := clockMinute(q.Value); err != nil || q.Reply.IsEmpty() {
					return fmt.Errorf("service %q quote needs a valid time and reply", id)
				}
			}
		}
	}
	return nil
}

func (t Tool) serviceParameters() json.RawMessage {
	ids := make([]string, 0, len(t.Service.Services))
	names := map[string]any{}
	for id, d := range t.Service.Services {
		ids = append(ids, id)
		for _, f := range d.Fields {
			names[f.Name] = map[string]any{"type": "string", "description": f.Label.For(LangZH) + "：复制客人原话中的对应片段，不转换数字或时间；未更改则省略。"}
		}
	}
	slices.Sort(ids)
	b, _ := json.Marshal(map[string]any{"type": "object", "properties": map[string]any{
		"service": map[string]any{"type": "string", "enum": ids},
		"action":  map[string]any{"type": "string", "enum": []string{"POLICY", "EVALUATE", "SUBMIT", "NEW"}},
		"fields":  map[string]any{"type": "object", "properties": names, "additionalProperties": false},
	}, "required": []string{"service", "action"}, "additionalProperties": false})
	return b
}

func matchesService(pattern, text string) bool {
	return pattern != "" && regexp.MustCompile(pattern).MatchString(text)
}

func (r *Runtime) serviceTools() map[string]Tool {
	found := map[string]Tool{}
	for name, t := range r.engine.Spec().Tools {
		if t.Kind == ToolKindService && t.Service != nil {
			found[name] = t
		}
	}
	return found
}

// HasServicePolicy lets the application avoid transcript work on ordinary flows.
func (r *Runtime) HasServicePolicy() bool {
	for _, t := range r.engine.Spec().Tools {
		if t.Kind == ToolKindService {
			return true
		}
	}
	return false
}

func (r *Runtime) serviceInstruction() string {
	if !r.HasServicePolicy() {
		return ""
	}
	var names []string
	for name, t := range r.serviceTools() {
		for _, d := range t.Service.Services {
			names = append(names, d.Name.For(r.engine.Lang())+" → "+name)
		}
	}
	slices.Sort(names)
	if r.engine.Lang() == LangZH {
		return "【配置化服务】" + strings.Join(names, "；") + "。这些项目办理前静默调用对应服务工具；只复制客人原话补充fields，缺项省略，不自选加急、不填费用同意。先EVALUATE，按status/reply衔接；仅工具允许且客人已确认才SUBMIT。不得绕过工具用take_message登记。工具成功可能只代表校验，只有REGISTERED才表示登记成功；其他业务照原规则。"
	}
	return "Configured service intake: " + strings.Join(names, "; ") + ". Silently EVALUATE before handling these services. Copy only the caller's exact field phrases; omit unchanged fields. Do not choose options or invent fee consent. Follow status/reply, then SUBMIT only when eligible and confirmed. Do not bypass this tool with take_message. Only REGISTERED means a request was saved; EVALUATE success is not registration. Other businesses retain their rules."
}
