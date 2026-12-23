// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func serviceTestDefinition() ServiceDefinition {
	return ServiceDefinition{
		Name: Text{ZH: "送洗", EN: "Laundry"}, MatchPattern: `送洗|洗衣|干洗|混洗|净烫|衣.*洗|laundry`, RequestPattern: `要洗|想洗|送洗|帮我洗|wash.*clothes`, WithdrawPattern: `不洗了|不用洗了`, DefaultOption: "NORMAL",
		Fields: []ServiceField{{Name: "items", Kind: "TEXT", IsRequired: true, Label: Text{ZH: "衣物", EN: "Items"}, Question: Text{ZH: "要洗什么？", EN: "Which items?"}}, {Name: "pickupTime", Kind: "LOCAL_TIME", IsRequired: true, IsNote: true, Label: Text{ZH: "上门取衣", EN: "Pickup"}, Question: Text{ZH: "您希望几点上门取要洗的衣服？", EN: "When should we collect the clothes?"}}},
		Options: map[string]ServiceOption{
			"NORMAL":  {Name: Text{ZH: "普通", EN: "Regular"}, IntentPattern: `不(?:用|要|需要)?加急|普通洗|正常洗|not express|regular`, IsConsentRequired: true, FeeNote: Text{ZH: "已接受15%服务费"}, Quotes: []ServiceQuote{{Field: "pickupTime", Op: OpLessThan, Value: "11:00", Reply: Text{ZH: "预计取衣当天晚上8点前送回，收取15%服务费，您看可以吗？"}}, {Field: "pickupTime", Op: OpGreaterThan, Value: "11:00", Reply: Text{ZH: "预计取衣次日下午1点前送回，收取15%服务费，您看可以吗？"}}}},
			"EXPRESS": {Name: Text{ZH: "加急", EN: "Express"}, IntentPattern: `加急|express`, AfterQuotePattern: `有点慢|太慢|更快`, Windows: []ServiceWindow{{Field: "pickupTime", Start: "08:00", End: "16:00"}}, Quote: Text{ZH: "加急收取50%服务费，实际取衣后预计4小时送回，可以吗？"}, IsConsentRequired: true, FeeNote: Text{ZH: "已接受50%服务费"}, IsFollowupAllowed: true, FollowupLabel: Text{ZH: "原送洗事项申请改加急"}},
		},
		UnavailableReply: Text{ZH: "该取衣时间无法办理加急，需要我帮您转人工确认一下吗？", EN: "Express is unavailable at that pickup time. Would you like a transfer?"}, SuccessReply: Text{ZH: "已为您登记。请问还有什么可以帮您？"}, FollowupReply: Text{ZH: "已为您登记加急需求。请问还有什么可以帮您？"}, NewRequestPattern: `另外|再洗|还要洗`,
	}
}

func serviceRuntime(t *testing.T, def ServiceDefinition, actions Actions) *Runtime {
	t.Helper()
	cfg := &ServiceConfig{Timezone: "Asia/Shanghai", Services: map[string]ServiceDefinition{"laundry": def}}
	b, _ := json.Marshal(map[string]any{"specVersion": "v2", "id": "service_test", "initialNode": "intake", "global": map[string]any{"persona": "Reception"}, "nodes": map[string]any{"intake": map[string]any{"instruction": "Handle services.", "tools": []string{"handle_service", "take_message", "transfer_to_agent"}}}, "tools": map[string]any{"handle_service": map[string]any{"kind": "service", "description": "Handle configured service requests.", "service": cfg}}})
	b = []byte(strings.ReplaceAll(strings.ReplaceAll(string(b), `"ZH":`, `"zh":`), `"EN":`, `"en":`))
	spec, err := Load(b)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := NewRuntime(NewEngine(spec, LangZH, SeedSlots("09898", "hotel", "9898", nil), log), actions, nil, []string{"hotel"}, log)
	r.now = func() time.Time { return time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC) }
	return r
}

func serviceCall(t *testing.T, r *Runtime, action string, fields map[string]string) map[string]any {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"service": "laundry", "action": action, "fields": fields})
	out, moved := r.Dispatch(t.Context(), "handle_service", string(b))
	if moved != "" {
		t.Fatalf("unexpected move: %s", moved)
	}
	return decodeOutput(t, out)
}
func setServiceWords(r *Runtime, words ...string) {
	turns := make([]ServiceCallerTurn, len(words))
	for i, w := range words {
		turns[i] = ServiceCallerTurn{Seq: i + 1, Text: w, At: r.now()}
	}
	r.SetServiceCallerTurns(turns)
}
func expectServiceStatus(t *testing.T, out map[string]any, want string) {
	t.Helper()
	if out["status"] != want {
		t.Fatalf("want %s, got %#v", want, out)
	}
}

func TestServiceOrdinaryPickupNeverImpliesExpress(t *testing.T) {
	for _, pickup := range []string{"下午5点", "上午7点", "晚上九点", "08:00", "16:00"} {
		t.Run(pickup, func(t *testing.T) {
			actions := &fakeActions{}
			r := serviceRuntime(t, serviceTestDefinition(), actions)
			setServiceWords(r, "我有两件衬衣要洗", pickup)
			out := serviceCall(t, r, "EVALUATE", map[string]string{"items": "两件衬衣", "pickupTime": pickup})
			expectServiceStatus(t, out, "AWAITING_CONSENT")
			if out["option"] != "NORMAL" || !strings.Contains(out["reply"].(string), "15%") || strings.Contains(out["reply"].(string), "50%") {
				t.Fatalf("wrong ordinary quote: %#v", out)
			}
			setServiceWords(r, "我有两件衬衣要洗", pickup, "可以")
			out = serviceCall(t, r, "SUBMIT", nil)
			expectServiceStatus(t, out, "REGISTERED")
			if len(actions.messages) != 1 || !strings.HasPrefix(actions.messages[0].Message, "09898房｜") || !strings.Contains(actions.messages[0].Message, "普通") || strings.Contains(actions.messages[0].Message, "预计") {
				t.Fatalf("wrong order: %#v", actions.messages)
			}
			out = serviceCall(t, r, "SUBMIT", nil)
			expectServiceStatus(t, out, "ALREADY_REGISTERED")
			if len(actions.messages) != 1 {
				t.Fatal("duplicate saved")
			}
		})
	}
}

func TestServiceExpressChangeKeepsOriginalPickupAndRefusesOutOfHours(t *testing.T) {
	for _, words := range []string{"能加急吗", "有点慢", "太慢了能更快吗"} {
		t.Run(words, func(t *testing.T) {
			a := &fakeActions{}
			r := serviceRuntime(t, serviceTestDefinition(), a)
			setServiceWords(r, "我有两件衬衣要洗", "下午五点")
			serviceCall(t, r, "EVALUATE", map[string]string{"items": "两件衬衣", "pickupTime": "下午五点"})
			setServiceWords(r, "我有两件衬衣要洗", "下午五点", words)
			out := serviceCall(t, r, "EVALUATE", nil)
			expectServiceStatus(t, out, "ASK_TRANSFER")
			if strings.Contains(out["reply"].(string), "50%") || strings.Contains(out["reply"].(string), "4小时") {
				t.Fatal("invalid express quote")
			}
			setServiceWords(r, "我有两件衬衣要洗", "下午五点", words, "可以，费用没问题")
			out = serviceCall(t, r, "SUBMIT", nil)
			expectServiceStatus(t, out, "ASK_TRANSFER")
			if len(a.messages) != 0 || len(a.transfers) != 0 {
				t.Fatal("out-of-window request acted on")
			}
		})
	}
}

func TestServiceExpressWindowBoundariesAndNow(t *testing.T) {
	for _, tc := range []struct{ pickup, status string }{{"07:59", "ASK_TRANSFER"}, {"08:00", "AWAITING_CONSENT"}, {"16:00", "AWAITING_CONSENT"}, {"16:01", "ASK_TRANSFER"}, {"23:59", "ASK_TRANSFER"}, {"00:00", "ASK_TRANSFER"}, {"现在", "AWAITING_CONSENT"}} {
		t.Run(tc.pickup, func(t *testing.T) {
			a := &fakeActions{}
			r := serviceRuntime(t, serviceTestDefinition(), a)
			setServiceWords(r, "我有两件衣服要洗，帮我加急", tc.pickup)
			out := serviceCall(t, r, "SUBMIT", map[string]string{"items": "两件衣服", "pickupTime": tc.pickup})
			expectServiceStatus(t, out, tc.status)
			if len(a.messages) > 0 {
				t.Fatal("unconfirmed fee was saved")
			}
			if tc.status == "AWAITING_CONSENT" {
				setServiceWords(r, "我有两件衣服要洗，帮我加急", tc.pickup, "可以")
				expectServiceStatus(t, serviceCall(t, r, "SUBMIT", nil), "REGISTERED")
			}
		})
	}
}

func TestServiceFieldsAndConsentAreGroundedInCallerWords(t *testing.T) {
	a := &fakeActions{}
	r := serviceRuntime(t, serviceTestDefinition(), a)
	setServiceWords(r, "我有两件衣服要洗", "下午5点")
	out := serviceCall(t, r, "EVALUATE", map[string]string{"items": "两件衣服", "pickupTime": "下午3点"})
	if out["ok"] != "0" {
		t.Fatal("invented time accepted")
	}
	out = serviceCall(t, r, "EVALUATE", map[string]string{"items": "两件衣服", "pickupTime": "17:00"})
	if out["ok"] != "0" {
		t.Fatal("ungrounded normalized time accepted")
	}
	expectServiceStatus(t, serviceCall(t, r, "EVALUATE", map[string]string{"items": "两件衣服", "pickupTime": "下午5点"}), "AWAITING_CONSENT")
	expectServiceStatus(t, serviceCall(t, r, "SUBMIT", nil), "AWAITING_CONSENT")
	setServiceWords(r, "我有两件衣服要洗", "下午5点", "嗯")
	expectServiceStatus(t, serviceCall(t, r, "SUBMIT", nil), "AWAITING_CONSENT")
	if len(a.messages) != 0 {
		t.Fatal("silence/acknowledgement granted consent")
	}
}

func TestServiceExplicitTimeChangeAndOptionFeeReconfirmation(t *testing.T) {
	a := &fakeActions{}
	r := serviceRuntime(t, serviceTestDefinition(), a)
	words := []string{"我有两件衣服要洗", "下午5点"}
	setServiceWords(r, words...)
	serviceCall(t, r, "EVALUATE", map[string]string{"items": "两件衣服", "pickupTime": "下午5点"})
	words = append(words, "能加急吗")
	setServiceWords(r, words...)
	expectServiceStatus(t, serviceCall(t, r, "EVALUATE", nil), "ASK_TRANSFER")
	words = append(words, "那改成下午3点取")
	setServiceWords(r, words...)
	expectServiceStatus(t, serviceCall(t, r, "EVALUATE", map[string]string{"pickupTime": "下午3点"}), "AWAITING_CONSENT")
	words = append(words, "可以")
	setServiceWords(r, words...)
	expectServiceStatus(t, serviceCall(t, r, "SUBMIT", nil), "REGISTERED")
	if !strings.Contains(a.messages[0].Message, "下午3点") || strings.Contains(a.messages[0].Message, "下午5点") {
		t.Fatal(a.messages)
	}
}

func TestServiceLaterExpressCreatesOnlyOneFollowup(t *testing.T) {
	a := &fakeActions{}
	r := serviceRuntime(t, serviceTestDefinition(), a)
	words := []string{"我有两件衣服要洗", "下午2点"}
	setServiceWords(r, words...)
	serviceCall(t, r, "EVALUATE", map[string]string{"items": "两件衣服", "pickupTime": "下午2点"})
	words = append(words, "可以")
	setServiceWords(r, words...)
	expectServiceStatus(t, serviceCall(t, r, "SUBMIT", nil), "REGISTERED")
	words = append(words, "帮我改加急")
	setServiceWords(r, words...)
	expectServiceStatus(t, serviceCall(t, r, "SUBMIT", nil), "AWAITING_CONSENT")
	if len(a.messages) != 1 {
		t.Fatal("ordinary fee consent reused for express")
	}
	words = append(words, "同意")
	setServiceWords(r, words...)
	expectServiceStatus(t, serviceCall(t, r, "SUBMIT", nil), "REGISTERED")
	expectServiceStatus(t, serviceCall(t, r, "SUBMIT", nil), "ALREADY_REGISTERED")
	if len(a.messages) != 2 || !strings.Contains(a.messages[1].Message, "原送洗事项申请改加急") {
		t.Fatal(a.messages)
	}
}

type uncertainServiceActions struct {
	fakeActions
	attempts int
}

func (a *uncertainServiceActions) TakeMessage(context.Context, MessageRequest) (Result, error) {
	a.attempts++
	return Result{}, errors.New("timeout")
}
func TestServiceUncertainSubmissionNeverRetries(t *testing.T) {
	a := &uncertainServiceActions{}
	r := serviceRuntime(t, serviceTestDefinition(), a)
	setServiceWords(r, "我要洗两件衣服", "下午2点")
	serviceCall(t, r, "EVALUATE", map[string]string{"items": "两件衣服", "pickupTime": "下午2点"})
	setServiceWords(r, "我要洗两件衣服", "下午2点", "可以")
	expectServiceStatus(t, serviceCall(t, r, "SUBMIT", nil), "OUTCOME_UNKNOWN")
	expectServiceStatus(t, serviceCall(t, r, "SUBMIT", nil), "OUTCOME_UNKNOWN")
	if a.attempts != 1 {
		t.Fatalf("uncertain write retried: %d attempts", a.attempts)
	}
}

func TestServiceBypassAndUnconfiguredCalls(t *testing.T) {
	a := &fakeActions{}
	r := serviceRuntime(t, serviceTestDefinition(), a)
	out, _ := r.Dispatch(t.Context(), ToolTakeMessage, `{"message":"09898房，加急洗衣，两件衣服"}`)
	if decodeOutput(t, out)["ok"] != "0" || len(a.messages) != 0 {
		t.Fatal(out)
	}
	out, _ = r.Dispatch(t.Context(), ToolTakeMessage, `{"message":"09898房，送两支牙刷"}`)
	if decodeOutput(t, out)["ok"] != "1" || len(a.messages) != 1 {
		t.Fatal(out)
	}
	setServiceWords(r, "不洗了")
	out, _ = r.Dispatch(t.Context(), ToolTakeMessage, `{"message":"09898房，取消申请：取消送洗"}`)
	if decodeOutput(t, out)["ok"] != "1" {
		t.Fatal("existing cancellation path blocked")
	}
	plain := testRuntime(t, &fakeActions{}, "")
	plain.Engine().ReturnTo("report")
	if plain.HasServicePolicy() {
		t.Fatal("policy enabled without opt-in")
	}
	out, _ = plain.Dispatch(t.Context(), ToolTakeMessage, `{"message":"加急洗衣"}`)
	if decodeOutput(t, out)["ok"] != "1" {
		t.Fatal("unconfigured hotel changed")
	}
}

func TestServiceCanConfigureAnotherReservationWithoutLaundryRules(t *testing.T) {
	d := ServiceDefinition{Name: Text{ZH: "SPA预约"}, MatchPattern: `SPA`, RequestPattern: `预约`, DefaultOption: "BOOK", IsReservation: true, Fields: []ServiceField{{Name: "people", Kind: "QUANTITY", IsRequired: true, Label: Text{ZH: "人数"}, Question: Text{ZH: "几位？"}}}, Options: map[string]ServiceOption{"BOOK": {Name: Text{ZH: "预约申请"}, Quote: Text{ZH: "可以登记预约需求。"}}}, UnavailableReply: Text{ZH: "请酒店确认。"}, SuccessReply: Text{ZH: "已为您登记预约需求，稍后会安排酒店联系您，请问还有什么可以帮您？"}}
	a := &fakeActions{}
	r := serviceRuntime(t, d, a)
	setServiceWords(r, "我想预约两位SPA")
	out := serviceCall(t, r, "SUBMIT", map[string]string{"people": "两"})
	expectServiceStatus(t, out, "REGISTERED")
	if len(a.messages) != 1 || !strings.Contains(a.messages[0].Message, "预订单") || !strings.Contains(a.messages[0].Message, "请酒店收到后立即回访确认") || strings.Contains(a.messages[0].Message, "洗衣") {
		t.Fatal(a.messages)
	}
}

func TestServiceTimeParsesActualCallerClocks(t *testing.T) {
	now := time.Date(2026, 12, 23, 17, 0, 0, 0, time.FixedZone("CST", 8*3600))
	for raw, want := range map[string]string{"下午五点": "17:00", "下午5点": "17:00", "上午八点半": "08:30", "16:01": "16:01", "下午三点一刻": "15:15", "晚上十二点": "00:00", "现在": "17:00", "3 pm": "15:00", "12:30 am": "00:30", "8:15 AM": "08:15"} {
		got, err := serviceTime(raw, now)
		if err != nil || got != want {
			t.Errorf("%s => %s %v, want %s", raw, got, err, want)
		}
	}
	for _, raw := range []string{"五点", "下午25点", "上午8点或下午5点", "不知道"} {
		if _, err := serviceTime(raw, now); err == nil {
			t.Errorf("ambiguous clock accepted: %s", raw)
		}
	}
}

func TestServiceRejectsInvalidConfigurationAtLoad(t *testing.T) {
	for name, mutate := range map[string]func(*ServiceConfig){"bad timezone": func(c *ServiceConfig) { c.Timezone = "Bad/Zone" }, "bad pattern": func(c *ServiceConfig) { d := c.Services["laundry"]; d.MatchPattern = "["; c.Services["laundry"] = d }, "bad boundary": func(c *ServiceConfig) {
		d := c.Services["laundry"]
		o := d.Options["EXPRESS"]
		o.Windows[0].End = "25:00"
		d.Options["EXPRESS"] = o
		c.Services["laundry"] = d
	}, "missing default": func(c *ServiceConfig) {
		d := c.Services["laundry"]
		d.DefaultOption = "MISSING"
		c.Services["laundry"] = d
	}} {
		t.Run(name, func(t *testing.T) {
			c := &ServiceConfig{Timezone: "Asia/Shanghai", Services: map[string]ServiceDefinition{"laundry": serviceTestDefinition()}}
			mutate(c)
			if c.validate() == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}
}

func TestServiceWithdrawalAndHistoricalOptionsCannotBeResubmitted(t *testing.T) {
	a := &fakeActions{}
	d := serviceTestDefinition()
	d.WithdrawPattern = `不洗了`
	r := serviceRuntime(t, d, a)
	setServiceWords(r, "我要洗两件衣服", "下午2点")
	serviceCall(t, r, "EVALUATE", map[string]string{"items": "两件衣服", "pickupTime": "下午2点"})
	setServiceWords(r, "我要洗两件衣服", "下午2点", "可以", "不洗了")
	expectServiceStatus(t, serviceCall(t, r, "SUBMIT", nil), "WITHDRAWN")
	if len(a.messages) != 0 {
		t.Fatal("withdrawn request registered")
	}
}

func TestServicePolicyLookupDoesNotRequireOrChangeCallerState(t *testing.T) {
	a := &fakeActions{}
	r := serviceRuntime(t, serviceTestDefinition(), a)
	expectServiceStatus(t, serviceCall(t, r, "POLICY", nil), "POLICY")
	if len(r.services) != 0 || len(a.messages) != 0 {
		t.Fatal("policy lookup created application state")
	}
}

func TestServiceSavedCancellationDoesNotClaimTheOrderWasCanceled(t *testing.T) {
	a := &fakeActions{}
	r := serviceRuntime(t, serviceTestDefinition(), a)
	setServiceWords(r, "我要洗两件衣服", "下午2点")
	serviceCall(t, r, "EVALUATE", map[string]string{"items": "两件衣服", "pickupTime": "下午2点"})
	setServiceWords(r, "我要洗两件衣服", "下午2点", "可以")
	expectServiceStatus(t, serviceCall(t, r, "SUBMIT", nil), "REGISTERED")
	setServiceWords(r, "我要洗两件衣服", "下午2点", "可以", "不洗了")
	expectServiceStatus(t, serviceCall(t, r, "SUBMIT", nil), "CANCELLATION_REQUIRED")
	if len(a.messages) != 1 {
		t.Fatal("cancellation changed the saved order")
	}
}

func TestServiceNewRequestNeedsNewEvidenceAndDoesNotReuseOldFields(t *testing.T) {
	a := &fakeActions{}
	r := serviceRuntime(t, serviceTestDefinition(), a)
	words := []string{"我要洗两件衣服", "下午2点"}
	setServiceWords(r, words...)
	serviceCall(t, r, "EVALUATE", map[string]string{"items": "两件衣服", "pickupTime": "下午2点"})
	words = append(words, "可以")
	setServiceWords(r, words...)
	expectServiceStatus(t, serviceCall(t, r, "SUBMIT", nil), "REGISTERED")
	if out := serviceCall(t, r, "NEW", nil); out["ok"] != "0" {
		t.Fatal("repetition reset state")
	}
	words = append(words, "另外还要洗一条裤子")
	setServiceWords(r, words...)
	expectServiceStatus(t, serviceCall(t, r, "NEW", map[string]string{"items": "一条裤子"}), "NEEDS_FIELD")
	if out := serviceCall(t, r, "EVALUATE", map[string]string{"pickupTime": "下午2点"}); out["ok"] != "0" {
		t.Fatal("new request reused old time")
	}
	if len(a.messages) != 1 {
		t.Fatal("new request prematurely saved")
	}
}

func TestServiceEarlierUnrelatedExpressDoesNotChangeLaundryOption(t *testing.T) {
	a := &fakeActions{}
	r := serviceRuntime(t, serviceTestDefinition(), a)
	setServiceWords(r, "牙刷帮我加急送", "我要洗两件衣服", "下午5点")
	out := serviceCall(t, r, "EVALUATE", map[string]string{"items": "两件衣服", "pickupTime": "下午5点"})
	expectServiceStatus(t, out, "AWAITING_CONSENT")
	if out["option"] != "NORMAL" {
		t.Fatal("unrelated express leaked into laundry")
	}
}

func TestServiceInquiryCannotBecomeReadyOrCreateAnOrder(t *testing.T) {
	a := &fakeActions{}
	r := serviceRuntime(t, serviceTestDefinition(), a)
	setServiceWords(r, "洗衣多少钱", "下午2点", "可以")
	for _, action := range []string{"EVALUATE", "SUBMIT"} {
		out := serviceCall(t, r, action, map[string]string{"pickupTime": "下午2点"})
		expectServiceStatus(t, out, "NEEDS_REQUEST")
		if out["canSubmit"] != false {
			t.Fatal("inquiry could submit")
		}
	}
	if len(a.messages) != 0 {
		t.Fatal("inquiry created an order")
	}
}
