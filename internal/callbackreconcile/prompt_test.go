// SPDX-License-Identifier: Apache-2.0

package callbackreconcile

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

func TestParseAnswerRequiresCustomerEvidenceAndDeduplicates(t *testing.T) {
	lines := []store.TranscriptLine{
		{Seq: 1, Speaker: store.SpeakerCustomer, Kind: store.TranscriptKindText,
			Content: map[string]any{"text": "送一双拖鞋"}},
		{Seq: 2, Speaker: store.SpeakerBot, Kind: store.TranscriptKindText,
			Content: map[string]any{"text": "已登记"}},
	}
	raw := `{"expectedCount":1,"missingCallbacks":[` +
		`{"message":" 送一双拖鞋 ","evidenceSeqs":[1,1],"policyEvidence":"成人拖鞋"},` +
		`{"message":"送一双拖鞋","evidenceSeqs":[1],"policyEvidence":"成人拖鞋"}]}`
	got, err := parseAnswer(raw, lines)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.MissingCallbacks) != 1 || got.MissingCallbacks[0].Message != "送一双拖鞋" ||
		len(got.MissingCallbacks[0].EvidenceSeqs) != 1 {
		t.Fatalf("answer = %+v", got)
	}

	for _, bad := range []string{
		`{"expectedCount":1,"missingCallbacks":[{"message":"送拖鞋","evidenceSeqs":[2],"policyEvidence":"成人拖鞋"}]}`,
		`{"expectedCount":1,"missingCallbacks":[{"message":"送拖鞋","evidenceSeqs":[],"policyEvidence":"成人拖鞋"}]}`,
		`{"expectedCount":1,"missingCallbacks":[],"extra":true}`,
	} {
		if _, err := parseAnswer(bad, lines); err == nil {
			t.Errorf("accepted invalid answer %s", bad)
		}
	}
}

func TestNonDeliveryCallbackMayLeavePolicyEvidenceEmpty(t *testing.T) {
	lines := []store.TranscriptLine{{Seq: 1, Speaker: store.SpeakerCustomer,
		Kind: store.TranscriptKindText, Content: map[string]any{"text": "空调不制冷，请安排维修"}}}
	answer, err := parseAnswer(`{"expectedCount":1,"missingCallbacks":[{"message":"913房，空调不制冷，请安排维修","evidenceSeqs":[1],"policyEvidence":""}]}`, lines)
	if err != nil {
		t.Fatal(err)
	}
	flowPolicy := json.RawMessage(`{"nodes":{"welcome":{"instruction":{"zh":"【可送物品】\n矿泉水"}}}}`)
	if err := validateMessageFacts(answer, lines, flowPolicy, "913"); err != nil {
		t.Fatalf("non-delivery callback with empty policy evidence was refused: %v", err)
	}
}

func TestNonEmptyPolicyEvidenceStillRequiresADeliverableItem(t *testing.T) {
	lines := []store.TranscriptLine{{Seq: 1, Speaker: store.SpeakerCustomer,
		Kind: store.TranscriptKindText, Content: map[string]any{"text": "空调不制冷，请安排维修"}}}
	answer := modelAnswer{MissingCallbacks: []missingCallback{{
		Message: "913房，空调不制冷，请安排维修", EvidenceSeqs: []int{1}, PolicyEvidence: "空调维修",
	}}}
	flowPolicy := json.RawMessage(`{"nodes":{"welcome":{"instruction":{"zh":"【可送物品】\n矿泉水"}}}}`)
	if err := validateMessageFacts(answer, lines, flowPolicy, "913"); err == nil {
		t.Fatal("non-empty policy evidence outside deliverableItems was accepted")
	}
}

func TestAValidMissingCallbackIsNotRejectedForAnIncorrectSummaryCount(t *testing.T) {
	lines := []store.TranscriptLine{{Seq: 1, Speaker: store.SpeakerCustomer,
		Kind: store.TranscriptKindText, Content: map[string]any{"text": "送拖鞋"}}}
	got, err := parseAnswer(`{"expectedCount":0,"missingCallbacks":[{"message":"送拖鞋","evidenceSeqs":[1],"policyEvidence":"成人拖鞋"}]}`, lines)
	if err != nil || len(got.MissingCallbacks) != 1 {
		t.Fatalf("answer = %+v, err %v", got, err)
	}
}

func TestPromptKeepsOnlyDeliverableItemsFromTheFlow(t *testing.T) {
	raw := json.RawMessage(`{
		"id":"hotel","entry":"hotel","initialNode":"welcome",
		"global":{"persona":{"zh":"酒店前台"},"rules":{"zh":["配送需要登记"]},"alwaysAllowedTools":["take_message"],"voice":"v"},
		"nodes":{"welcome":{"instruction":{"zh":"了解需求\n【可送物品】\n矿泉水、成人拖鞋"},"tools":["order_lookup"],"transitions":[],"announce":{"zh":"欢迎"}}},
		"tools":{"order_lookup":{"http":{"baseUrl":"https://private.example","headers":{"Authorization":"secret"}}}}
	}`)
	prompt, err := buildPrompt(store.CDR{CallType: "INBOUND", FromNumber: "913"}, raw, nil, nil, 24000)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"trustedCallerNumber":"913"`, `"deliverableItems":["矿泉水","成人拖鞋"]`} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q: %s", want, prompt)
		}
	}
	for _, forbidden := range []string{
		"酒店前台", "配送需要登记", "take_message", "了解需求", "order_lookup",
		"private.example", "Authorization", "secret", `"voice"`, `"announce"`, `"transitions"`,
	} {
		if strings.Contains(prompt, forbidden) {
			t.Errorf("prompt contains non-deliverable flow content %q: %s", forbidden, prompt)
		}
	}
}

func TestSystemPromptCombinesSupportedItemsIntoOneMissingCallback(t *testing.T) {
	for _, want := range []string{
		"逐项分析客户提出的多个需酒店后续办理的具体服务事项",
		"合并为一条 missingCallback",
		"message 用逗号分隔",
		"不得漏项、重复或拆分为多条",
		"没有缺失事项时，missingCallbacks 必须为空",
		"所有事项的 policyEvidence 一律填写空字符串，不再用于送物清单校验。",
		"message 中列出的每个送物项，都必须是 deliverableItems 中某个具体物品的语义等价物",
	} {
		if !strings.Contains(systemPrompt, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
}

func TestSystemPromptRequiresSpokenRegistrationAndTheFinalSelfCheck(t *testing.T) {
	for _, want := range []string{
		`BOT 在转写中口头说"已登记、已记录、已为您登记、稍后送到"等，只是口头确认，不代表回访工单已创建`,
		`是否已创建只以 existingCallbackMessages 为准`,
		`即使 BOT 口头说已登记，也必须生成 missingCallback`,
		`输出前自检：先判断客户是否提出了可受理且未登记的具体服务事项`,
		`expectedCount = existingCallbackMessages 的条数 + missingCallbacks 的条数`,
		`同一通话中不同物品在 message 中用逗号分隔列出，但仍合并在同一条 missingCallback 内，不拆分为多条。`,
		`不在清单中的物品、政策说明文字（如"超出收费""须先询问是否转人工确认费用"）不得写入 message`,
		`"policyEvidence":""`,
	} {
		if !strings.Contains(systemPrompt, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
	for _, gone := range []string{
		`"policyEvidence":"..."`,
		`不同物品分别生成回访`,
		`送物事项的 policyEvidence 必须原样填写`,
		`policyEvidence 为空时不做送物清单校验`,
	} {
		if strings.Contains(systemPrompt, gone) {
			t.Errorf("system prompt still contains old rule %q", gone)
		}
	}
}

func TestSystemPromptTreatsTransferAsRoutingButKeepsOtherMissingItems(t *testing.T) {
	for _, want := range []string{
		"转人工、转接不是回访事项",
		"不得为这些话术生成 missingCallback",
		"已经转人工不影响其他漏项",
		"不要因为已经转人工就整通不补",
		"不引用转人工请求或 BOT 的转接播报",
		"不得包含“转人工”",
		"missingCallbacks 仍为空",
	} {
		if !strings.Contains(systemPrompt, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
}

func TestPromptCarriesTheTrustedCallerWithoutTheFlowTemplate(t *testing.T) {
	raw := json.RawMessage(`{"nodes":{"welcome":{"instruction":{"zh":"message以{slots.caller}房开头"}}}}`)
	prompt, err := buildPrompt(store.CDR{CallType: "INBOUND", FromNumber: "913"}, raw, nil, nil, 24000)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, `"trustedCallerNumber":"913"`) || strings.Contains(prompt, "message以") ||
		strings.Contains(prompt, "slots.caller") {
		t.Fatalf("prompt leaked the flow template or lost the trusted caller: %s", prompt)
	}
}

func TestPromptCompactsTheTranscriptAndExistingCallbacks(t *testing.T) {
	raw := json.RawMessage(`{"nodes":{"welcome":{"instruction":{"zh":"【可送物品】\n矿泉水"}}}}`)
	lines := []store.TranscriptLine{
		{Seq: 1, Speaker: store.SpeakerCustomer, Kind: store.TranscriptKindText, Content: map[string]any{"text": "送瓶水"}},
		{Seq: 2, Speaker: store.SpeakerBot, Kind: store.TranscriptKindText, Content: map[string]any{"text": "好的"}},
		{Seq: 3, Speaker: store.SpeakerBot, Kind: store.TranscriptKindToolCall, Content: map[string]any{"text": "take_message"}},
	}
	callbacks := []store.Callback{{Message: "913房送一瓶矿泉水", Status: "OPEN"}}
	prompt, err := buildPrompt(store.CDR{CallType: "INBOUND", FromNumber: "913"}, raw, lines, callbacks, 24000)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"送瓶水", "好的", "913房送一瓶矿泉水"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q: %s", want, prompt)
		}
	}
	for _, forbidden := range []string{"take_message", `"status":"OPEN"`, `"toolName"`} {
		if strings.Contains(prompt, forbidden) {
			t.Errorf("prompt contains unnecessary transcript or callback data %q: %s", forbidden, prompt)
		}
	}
}

func TestMessageFactsRejectAnInventedRoomAndAcceptTheTrustedRoom(t *testing.T) {
	lines := []store.TranscriptLine{{Seq: 3, Speaker: store.SpeakerCustomer,
		Kind: store.TranscriptKindText, Content: map[string]any{"text": "给我送瓶水"}}}
	flowPolicy := json.RawMessage(`{"nodes":{"welcome":{"instruction":{"zh":"message以{slots.caller}房开头\n【可送物品】\n矿泉水"}}}}`)
	bad := modelAnswer{MissingCallbacks: []missingCallback{{Message: "2108房送瓶水", EvidenceSeqs: []int{3}, PolicyEvidence: "矿泉水"}}}
	if err := validateMessageFacts(bad, lines, flowPolicy, "913"); err == nil {
		t.Fatal("an invented room number was accepted")
	}
	good := modelAnswer{MissingCallbacks: []missingCallback{{Message: "913房送瓶水", EvidenceSeqs: []int{3}, PolicyEvidence: "矿泉水"}}}
	if err := validateMessageFacts(good, lines, flowPolicy, "913"); err != nil {
		t.Fatalf("the trusted room was refused: %v", err)
	}
}

func TestRequiredRoomPrefixIsAppliedOutsideTheModel(t *testing.T) {
	flowPolicy := json.RawMessage(`{"nodes":{"welcome":{"instruction":{"zh":"message以{slots.caller}房开头\n【可送物品】\n矿泉水"}}}}`)
	answer := modelAnswer{MissingCallbacks: []missingCallback{{
		Message: "送一瓶矿泉水", EvidenceSeqs: []int{3}, PolicyEvidence: "矿泉水",
	}}}
	answer = applyRequiredRoomPrefix(answer, flowPolicy, "913")
	if got := answer.MissingCallbacks[0].Message; got != "913房送一瓶矿泉水" {
		t.Fatalf("message = %q", got)
	}
}

func TestMessageFactsRejectARequestTheBotSaidWasUnavailable(t *testing.T) {
	lines := []store.TranscriptLine{
		{Seq: 4, Speaker: store.SpeakerBot, Kind: store.TranscriptKindText,
			Content: map[string]any{"text": "我们这边没有水果配送服务。"}},
		{Seq: 5, Speaker: store.SpeakerCustomer, Kind: store.TranscriptKindText,
			Content: map[string]any{"text": "给我送水果过来。"}},
	}
	flowPolicy := json.RawMessage(`{"nodes":{"welcome":{"instruction":{"zh":"message以{slots.caller}房开头"}}}}`)
	answer := modelAnswer{MissingCallbacks: []missingCallback{{Message: "913房送水果", EvidenceSeqs: []int{5}, PolicyEvidence: "水果"}}}
	filtered, removed := filterRefusedCallbacks(answer, lines, "913")
	if removed != 1 || len(filtered.MissingCallbacks) != 0 {
		t.Fatalf("an explicitly refused request was not removed: %+v, removed %d", filtered, removed)
	}
	if err := validateMessageFacts(filtered, lines, flowPolicy, "913"); err != nil {
		t.Fatalf("the filtered result was refused: %v", err)
	}
}

func TestAnUnrelatedRefusalDoesNotBlockASupportedItem(t *testing.T) {
	lines := []store.TranscriptLine{
		{Seq: 2, Speaker: store.SpeakerBot, Kind: store.TranscriptKindText,
			Content: map[string]any{"text": "我们没有水果配送服务。"}},
		{Seq: 3, Speaker: store.SpeakerCustomer, Kind: store.TranscriptKindText,
			Content: map[string]any{"text": "送一双成人拖鞋。"}},
	}
	flowPolicy := json.RawMessage(`{"nodes":{"welcome":{"instruction":{"zh":"message以{slots.caller}房开头\n【可送物品】\n成人拖鞋"}}}}`)
	answer := modelAnswer{MissingCallbacks: []missingCallback{{Message: "913房送一双成人拖鞋", EvidenceSeqs: []int{3}, PolicyEvidence: "成人拖鞋"}}}
	filtered, removed := filterRefusedCallbacks(answer, lines, "913")
	if removed != 0 || len(filtered.MissingCallbacks) != 1 {
		t.Fatalf("an unrelated refusal removed a supported item: %+v, removed %d", filtered, removed)
	}
	if err := validateMessageFacts(filtered, lines, flowPolicy, "913"); err != nil {
		t.Fatalf("an unrelated refusal blocked a supported item: %v", err)
	}
}

func TestDeliveryNeedsConcreteEvidenceFromTheDeliverableList(t *testing.T) {
	lines := []store.TranscriptLine{{Seq: 1, Speaker: store.SpeakerCustomer,
		Kind: store.TranscriptKindText, Content: map[string]any{"text": "给我送水果"}}}
	flowPolicy := json.RawMessage(`{"nodes":{"welcome":{"instruction":{"zh":"message以{slots.caller}房开头\n【可送物品】\n矿泉水、成人拖鞋"}}}}`)
	unsupported := modelAnswer{MissingCallbacks: []missingCallback{{
		Message: "913房送水果", EvidenceSeqs: []int{1}, PolicyEvidence: "水果",
	}}}
	if err := validateMessageFacts(unsupported, lines, flowPolicy, "913"); err == nil ||
		!strings.Contains(err.Error(), "not present") {
		t.Fatalf("an item absent from the flow list was accepted: %v", err)
	}

	lines[0].Content["text"] = "给我送瓶水"
	mapped := modelAnswer{MissingCallbacks: []missingCallback{{
		Message: "913房送瓶水", EvidenceSeqs: []int{1}, PolicyEvidence: "矿泉水",
	}}}
	if err := validateMessageFacts(mapped, lines, flowPolicy, "913"); err != nil {
		t.Fatalf("the model's semantic match to a real list item was refused: %v", err)
	}
}

func TestAConciseCallbackMessageDoesNotNeedADeliveryKeyword(t *testing.T) {
	lines := []store.TranscriptLine{{Seq: 1, Speaker: store.SpeakerCustomer,
		Kind: store.TranscriptKindText, Content: map[string]any{"text": "送一个牙线"}}}
	flowPolicy := json.RawMessage(`{"nodes":{"welcome":{"instruction":{"zh":"【可送物品】\n牙线"}}}}`)
	answer := modelAnswer{MissingCallbacks: []missingCallback{{
		Message: "913房，一个牙线", EvidenceSeqs: []int{1}, PolicyEvidence: "牙线",
	}}}
	if err := validateMessageFacts(answer, lines, flowPolicy, "913"); err != nil {
		t.Fatalf("concise delivery callback was refused: %v", err)
	}
}

func TestPromptFitsAPublishedHotelFlowLargerThanTheOldBudget(t *testing.T) {
	instruction := strings.Repeat("酒店配送规则。", 3000)
	raw, err := json.Marshal(map[string]any{
		"id": "hotel", "entry": "hotel", "initialNode": "welcome",
		"global": map[string]any{"persona": map[string]string{"zh": "酒店前台"}},
		"nodes": map[string]any{"welcome": map[string]any{
			"instruction": map[string]string{"zh": instruction}, "tools": []string{"take_message"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildPrompt(store.CDR{}, raw, nil, nil, defaultBudgetChars); err != nil {
		t.Fatalf("the reconciliation budget refused a large published hotel flow: %v", err)
	}
}

func TestCallbackNumberUsesTheFarEnd(t *testing.T) {
	for _, tc := range []struct {
		callType, from, to, want string
	}{
		{"INBOUND", "13800138000", "95012", "13800138000"},
		{"INBOUND", "913", "8888", "913"},
		{"OUTBOUND", "95012", "13800138000", "13800138000"},
	} {
		got, ok := callbackNumber(store.CDR{CallType: tc.callType, FromNumber: tc.from, ToNumber: tc.to}, "86", "NATIONAL")
		if !ok || got != tc.want {
			t.Errorf("%s: number %q ok=%v, want %q", tc.callType, got, ok, tc.want)
		}
	}
}
