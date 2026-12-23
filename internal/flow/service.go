// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rasonyang/ai-native-callcenter/internal/provider"
)

// ServiceCallerTurn is a final caller utterance, supplied by the application.
// Sequence identity prevents tool-result turns from reusing a guest's consent.
type ServiceCallerTurn struct {
	Seq  int
	Text string
	At   time.Time
}

type serviceValue struct {
	Raw, Value string
	Seq        int
}
type serviceRequest struct {
	minSeq       int
	hasRequest   bool
	isWithdrawn  bool
	fields       map[string]serviceValue
	option       string
	lastSeq      int
	quoteSeq     int
	quoteOption  string
	isAccepted   bool
	isAmbiguous  bool
	fingerprint  string
	savedOptions map[string]bool
	submittedSeq int
	isUncertain  bool
}

var serviceYes = regexp.MustCompile(`(?i)^(嗯[，, ]*)?(可以[的啊呀]?|好[的啊呀]?|行[的啊]?|没问题|同意|接受|就这样|yes|yes please|ok(?:ay)?|sure|i agree|i accept)[。.!！ ]*$`)
var serviceNo = regexp.MustCompile(`(?i)^(不[，, ]*)?(不用[了]?|不要[了]?|不行|不可以|不接受|不同意|算了|no|no thanks)[。.!！ ]*$`)
var roomDigits = regexp.MustCompile(`^[0-9]{1,12}$`)

// SetServiceCallerTurns receives only final, non-backchannel caller utterances
// up to the utterance the current tool call answers. The runtime is single-owner.
func (r *Runtime) SetServiceCallerTurns(turns []ServiceCallerTurn) {
	if !r.HasServicePolicy() {
		return
	}
	r.serviceCallers = nil
	for _, t := range turns {
		if t.Seq <= 0 || strings.TrimSpace(t.Text) == "" {
			continue
		}
		found := false
		for _, have := range r.serviceCallers {
			if have.Seq == t.Seq {
				found = true
				break
			}
		}
		if !found {
			r.serviceCallers = append(r.serviceCallers, t)
		}
	}
	slices.SortFunc(r.serviceCallers, func(a, b ServiceCallerTurn) int { return a.Seq - b.Seq })
	if len(r.serviceCallers) > 32 {
		r.serviceCallers = slices.Clone(r.serviceCallers[len(r.serviceCallers)-32:])
	}
}

func (r *Runtime) latestServiceCaller() ServiceCallerTurn {
	if len(r.serviceCallers) == 0 {
		return ServiceCallerTurn{}
	}
	return r.serviceCallers[len(r.serviceCallers)-1]
}

func (r *Runtime) serviceState(key string, def ServiceDefinition) *serviceRequest {
	if r.services == nil {
		r.services = map[string]*serviceRequest{}
	}
	if r.services[key] == nil {
		r.services[key] = &serviceRequest{fields: map[string]serviceValue{}, option: def.DefaultOption}
	}
	return r.services[key]
}

func (r *Runtime) observeService(s *serviceRequest, d ServiceDefinition) {
	for _, t := range r.serviceCallers {
		if t.Seq <= s.lastSeq || t.Seq < s.minSeq {
			continue
		}
		if matchesService(d.WithdrawPattern, t.Text) {
			s.isWithdrawn = true
			s.isAccepted = false
		}
		if matchesService(d.RequestPattern, t.Text) {
			s.hasRequest = true
		}
		if !s.hasRequest {
			s.lastSeq = t.Seq
			continue
		}
		// An acknowledgement can accept only a quote already returned by this tool.
		if s.quoteSeq > 0 && t.Seq > s.quoteSeq && s.quoteOption == s.option {
			if serviceYes.MatchString(strings.TrimSpace(t.Text)) {
				s.isAccepted = true
			}
			if serviceNo.MatchString(strings.TrimSpace(t.Text)) {
				s.isAccepted = false
			}
		}
		matched := []string{}
		for id, o := range d.Options {
			if matchesService(o.IntentPattern, t.Text) || (s.quoteSeq > 0 && t.Seq > s.quoteSeq && matchesService(o.AfterQuotePattern, t.Text)) {
				matched = append(matched, id)
			}
		}
		// Explicit ordinary/negative-express wording has precedence over the express
		// word embedded in it. The default option's pattern is deliberately authored.
		if slices.Contains(matched, d.DefaultOption) {
			matched = []string{d.DefaultOption}
		}
		if len(matched) > 1 {
			s.isAmbiguous = true
		}
		if len(matched) == 1 {
			s.isAmbiguous = false
			if matched[0] != s.option {
				s.option = matched[0]
				s.isAccepted = false
				s.quoteOption = ""
				s.quoteSeq = 0
			}
		}
		s.lastSeq = t.Seq
	}
}

func (r *Runtime) runService(ctx context.Context, tool Tool, args map[string]any) (result Result, err error) {
	id := stringArg(args, "service")
	d, ok := tool.Service.Services[id]
	if !ok {
		return Failed("unknown configured service", "Use a service from the tool schema."), nil
	}
	action := stringArg(args, "action")
	if !slices.Contains([]string{"POLICY", "EVALUATE", "SUBMIT", "NEW"}, action) {
		return Failed("invalid service action", "Use EVALUATE or SUBMIT."), nil
	}

	if action == "POLICY" {
		options := map[string]any{}
		for name, o := range d.Options {
			quotes := []map[string]any{}
			for _, q := range o.Quotes {
				quotes = append(quotes, map[string]any{"field": q.Field, "op": q.Op, "value": q.Value, "reply": q.Reply.For(r.engine.Lang())})
			}
			options[name] = map[string]any{"name": o.Name.For(r.engine.Lang()), "windows": o.Windows, "quote": o.Quote.For(r.engine.Lang()), "quotes": quotes}
		}
		return Result{IsOK: true, Fields: map[string]any{"status": "POLICY"}, ModelOnly: map[string]any{"service": d.Name.For(r.engine.Lang()), "options": options}, Hint: "Answer only the policy asked about. This lookup does not establish eligibility, caller consent or registration; use EVALUATE for an application."}, nil
	}
	latest := r.latestServiceCaller()
	if latest.Seq == 0 {
		return r.serviceAnswer("NEEDS_CALLER", "", "请您再说一下具体需求。", "Please tell me what you need.", false), nil
	}
	key := tool.Name() + "." + id
	s := r.serviceState(key, d)
	defer func() {
		if result.ModelOnly == nil {
			result.ModelOnly = map[string]any{}
		}
		fields := map[string]string{}
		for name, v := range s.fields {
			fields[name] = v.Raw
		}
		result.ModelOnly["fields"] = fields
		r.log.Info("configured service decision", "event", "SERVICE_POLICY_DECIDED", "tool", tool.Name(), "service", id, "status", result.Fields["status"], "option", s.option)
	}()
	if action == "NEW" {
		if s.fingerprint == "" || latest.Seq <= s.submittedSeq || !matchesService(d.NewRequestPattern, latest.Text) {
			return Failed("a new independent request is not established", "Continue the existing service; do not reset its saved facts."), nil
		}
		s = &serviceRequest{fields: map[string]serviceValue{}, option: d.DefaultOption, lastSeq: latest.Seq - 1, minSeq: latest.Seq}
		r.services[key] = s
		action = "EVALUATE"
	}
	if latest.Seq < s.lastSeq {
		return Failed("this response answers an older caller turn", "Wait for the current request; do not submit stale service details."), nil
	}
	r.observeService(s, d)
	loc, _ := time.LoadLocation(tool.Service.Timezone)
	supplied := mapArg(args, "fields")
	candidate := maps.Clone(s.fields)
	for name, value := range supplied {
		var field *ServiceField
		for i := range d.Fields {
			if d.Fields[i].Name == name {
				field = &d.Fields[i]
				break
			}
		}
		raw, isString := value.(string)
		if field == nil || !isString || strings.TrimSpace(raw) == "" || utf8.RuneCountInString(raw) > MaxSlotValueLen {
			return Failed("invalid service field", "Copy only the caller's exact words into a declared field."), nil
		}
		raw = strings.TrimSpace(raw)
		if previous, ok := s.fields[name]; ok && raw == previous.Raw {
			continue
		}
		evidence := ServiceCallerTurn{}
		for _, t := range r.serviceCallers {
			if strings.Contains(t.Text, raw) && t.Seq >= candidate[name].Seq && t.Seq >= s.minSeq {
				evidence = t
			}
		}
		if evidence.Seq == 0 {
			return Failed("service field is not grounded in caller words", "Do not invent, normalize or change a field. Copy its original phrase, or omit it to keep the previously saved value."), nil
		}
		normalized := raw
		switch field.Kind {
		case "LOCAL_TIME":
			now := evidence.At
			if now.IsZero() {
				now = r.now()
			}
			var err error
			normalized, err = serviceTime(raw, now.In(loc))
			if err != nil {
				return r.serviceAnswer("NEEDS_FIELD", s.option, field.Question.For(LangZH), field.Question.For(LangEN), false), nil
			}
		case "QUANTITY":
			n, err := spokenNumber(raw)
			if err != nil || n <= 0 {
				return r.serviceAnswer("NEEDS_FIELD", s.option, field.Question.For(LangZH), field.Question.For(LangEN), false), nil
			}
			normalized = strconv.Itoa(n)
		}
		candidate[name] = serviceValue{Raw: raw, Value: normalized, Seq: evidence.Seq}
	}
	// A saved order is immutable. A permitted later option creates a follow-up,
	// rather than silently changing the request or washing the same clothes again.
	if s.fingerprint != "" {
		for name, v := range candidate {
			if prev, ok := s.fields[name]; !ok || v.Value != prev.Value {
				return r.serviceAnswer("ASK_TRANSFER", s.option, "已登记的内容需要请酒店核实修改，需要我帮您转人工吗？", "The hotel needs to check changes to a saved request. Would you like a transfer?", false), nil
			}
		}
	}
	s.fields = candidate
	if s.isWithdrawn {
		if s.fingerprint != "" || s.isUncertain {
			return r.serviceAnswer("CANCELLATION_REQUIRED", s.option, "这项需求已经提交，还需要向酒店申请取消。", "This request was submitted; a cancellation still needs to be requested from the hotel.", false), nil
		}
		return r.serviceAnswer("WITHDRAWN", s.option, "未提交的这项需求已撤回，不再登记。", "This unsubmitted request has been withdrawn; nothing will be registered.", false), nil
	}
	if s.isUncertain {
		return r.serviceAnswer("OUTCOME_UNKNOWN", s.option, "暂时无法确认是否登记成功，请勿重复提交。", "The registration outcome is not confirmed; do not submit it again.", false), nil
	}
	if !s.hasRequest {
		return r.serviceAnswer("NEEDS_REQUEST", s.option, "请您说一下需要办理的具体事项。", "Please tell me the service you would like to request.", false), nil
	}
	if s.isAmbiguous {
		return r.serviceAnswer("NEEDS_CLARIFICATION", s.option, "您希望按哪种方式办理？", "Which service option would you prefer?", false), nil
	}
	for _, f := range d.Fields {
		if f.IsRequired && s.fields[f.Name].Value == "" {
			return r.serviceAnswer("NEEDS_FIELD", s.option, f.Question.For(LangZH), f.Question.For(LangEN), false), nil
		}
	}
	option := d.Options[s.option]
	for _, w := range option.Windows {
		minute, err := clockMinute(s.fields[w.Field].Value)
		if err != nil {
			return r.serviceAnswer("NEEDS_FIELD", s.option, questionFor(d, w.Field, LangZH), questionFor(d, w.Field, LangEN), false), nil
		}
		start, _ := clockMinute(w.Start)
		end, _ := clockMinute(w.End)
		isOpen := minute >= start && minute <= end
		if start > end {
			isOpen = minute >= start || minute <= end
		}
		if !isOpen {
			return r.serviceAnswer(serviceUnavailableStatus(d), s.option, d.UnavailableReply.For(LangZH), d.UnavailableReply.For(LangEN), false), nil
		}
	}
	quote := option.Quote
	if len(option.Quotes) > 0 {
		quote = Text{}
		for _, q := range option.Quotes {
			v, err := clockMinute(s.fields[q.Field].Value)
			if err != nil {
				continue
			}
			want, _ := clockMinute(q.Value)
			if (q.Op == OpLessThan && v < want) || (q.Op == OpLessThanOrEqual && v <= want) || (q.Op == OpGreaterThan && v > want) || (q.Op == OpGreaterThanOrEqual && v >= want) || (q.Op == OpEqual && v == want) {
				quote = q.Reply
				break
			}
		}
		if quote.IsEmpty() {
			missing := d.UnresolvedReply
			if missing.IsEmpty() {
				missing = d.UnavailableReply
			}
			return r.serviceAnswer("ASK_TRANSFER", s.option, missing.For(LangZH), missing.For(LangEN), false), nil
		}
	}
	if s.savedOptions[s.option] {
		return r.serviceAnswer("ALREADY_REGISTERED", s.option, "这项需求已经登记，无需重复提交。", "This request is already registered; no duplicate was created.", false), nil
	}
	if s.fingerprint != "" && !option.IsFollowupAllowed {
		return r.serviceAnswer("ASK_TRANSFER", s.option, "这项变更需要酒店确认，需要我帮您转人工吗？", "The hotel needs to confirm this change. Would you like a transfer?", false), nil
	}
	if option.IsConsentRequired && !s.isAccepted {
		s.quoteSeq = latest.Seq
		s.quoteOption = s.option
		return r.serviceAnswer("AWAITING_CONSENT", s.option, quote.For(LangZH), quote.For(LangEN), false), nil
	}
	if action != "SUBMIT" {
		return r.serviceAnswer("READY", s.option, "", "", true), nil
	}
	if r.denied[ToolTakeMessage] {
		return Failed("message registration is disabled for this call", "Do not register this service."), nil
	}
	caller, _ := r.engine.Slot("caller")
	room, ok := caller.(string)
	if !ok || !roomDigits.MatchString(room) {
		return r.serviceAnswer("TRANSFER_REQUIRED", s.option, "需要请人工同事核实房间后办理。", "A colleague needs to verify the room before handling this request.", false), nil
	}
	message := room + "房｜"
	isFollowup := s.fingerprint != ""
	if isFollowup {
		message += option.FollowupLabel.For(LangZH) + "｜"
	} else if d.IsReservation {
		message += "预订单｜"
	}
	message += d.Name.For(LangZH) + "（" + option.Name.For(LangZH) + "）"
	var notes []string
	for _, f := range d.Fields {
		if v := s.fields[f.Name]; v.Value != "" {
			text := f.Label.For(LangZH) + "：" + v.Raw
			if f.IsNote {
				notes = append(notes, text)
			} else {
				message += "；" + text
			}
		}
	}
	if option.IsConsentRequired {
		notes = append(notes, option.FeeNote.For(LangZH))
	}
	if d.IsReservation {
		notes = append(notes, "请酒店收到后立即回访确认")
	}
	if len(notes) > 0 {
		message += "｜备注：" + strings.Join(notes, "；")
	}
	payload, _ := json.Marshal(struct {
		Option string
		Fields map[string]serviceValue
	}{s.option, s.fields})
	saved, saveErr := r.actions.TakeMessage(ctx, MessageRequest{Message: message})
	if saveErr != nil {
		s.isUncertain = true
		return r.serviceAnswer("OUTCOME_UNKNOWN", s.option, "暂时无法确认是否登记成功，请勿重复提交。", "The registration outcome is not confirmed; do not submit it again.", false), nil
	}
	if !saved.IsOK {
		return r.serviceAnswer("FAILED", s.option, "这次没登记成功，请稍后再试。", "This registration did not succeed.", false), nil
	}
	s.fingerprint = string(payload)
	if s.savedOptions == nil {
		s.savedOptions = map[string]bool{}
	}
	s.savedOptions[s.option] = true
	s.submittedSeq = latest.Seq
	reply := d.SuccessReply
	if isFollowup {
		reply = d.FollowupReply
	}
	return r.serviceAnswer("REGISTERED", s.option, reply.For(LangZH), reply.For(LangEN), false), nil
}

func questionFor(d ServiceDefinition, name, lang string) string {
	for _, f := range d.Fields {
		if f.Name == name {
			return f.Question.For(lang)
		}
	}
	return "Please clarify the missing detail."
}

func (r *Runtime) serviceAnswer(status, option, zh, en string, canSubmit bool) Result {
	reply := en
	if r.engine.Lang() == LangZH {
		reply = zh
	}
	hint := "Follow status and canSubmit; an evaluation is not a registration. Do not invent eligibility, fees, times or success."
	if status == "CANCELLATION_REQUIRED" {
		hint += " Follow the existing cancellation-application rules now; this result did not cancel or withdraw the saved request."
	}
	if reply != "" {
		hint += " " + provider.SayExactly(reply, r.engine.Lang())
	} else if canSubmit {
		hint += " Call SUBMIT silently now, preserving all fields."
	}
	r.log.Info("service policy evaluated", "event", "SERVICE_POLICY_EVALUATED", "status", status, "option", option, "canSubmit", canSubmit)
	return Result{IsOK: status != "FAILED" && status != "OUTCOME_UNKNOWN", Fields: map[string]any{"status": status}, ModelOnly: map[string]any{"option": option, "reply": reply, "canSubmit": canSubmit}, Hint: hint}
}

// refuseServiceBypass leaves other businesses and cancellation applications on
// their existing paths. Matching service registrations must use their policy.
func (r *Runtime) refuseServiceBypass(args map[string]any) (Result, bool) {
	message := stringArg(args, "message")
	for name, t := range r.serviceTools() {
		for _, d := range t.Service.Services {
			if matchesService(d.MatchPattern, message) {
				if strings.Contains(message, "取消申请") && matchesService(d.WithdrawPattern, r.latestServiceCaller().Text) {
					return Result{}, false
				}
				r.log.Info("direct service registration refused", "event", "SERVICE_POLICY_BYPASS_REFUSED", "tool", name)
				return Failed("this service must be evaluated and registered through "+name, "Do not claim registration. Silently call "+name+" with EVALUATE, preserve the original caller facts, and follow its result."), true
			}
		}
	}
	return Result{}, false
}

func serviceUnavailableStatus(d ServiceDefinition) string {
	if d.OnUnavailable != "" {
		return d.OnUnavailable
	}
	return "ASK_TRANSFER"
}
