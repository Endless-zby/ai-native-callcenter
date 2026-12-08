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
		`{"message":" 送一双拖鞋 ","evidenceSeqs":[1,1]},` +
		`{"message":"送一双拖鞋","evidenceSeqs":[1]}]}`
	got, err := parseAnswer(raw, lines)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.MissingCallbacks) != 1 || got.MissingCallbacks[0].Message != "送一双拖鞋" ||
		len(got.MissingCallbacks[0].EvidenceSeqs) != 1 {
		t.Fatalf("answer = %+v", got)
	}

	for _, bad := range []string{
		`{"expectedCount":1,"missingCallbacks":[{"message":"送拖鞋","evidenceSeqs":[2]}]}`,
		`{"expectedCount":1,"missingCallbacks":[{"message":"送拖鞋","evidenceSeqs":[]}]}`,
		`{"expectedCount":1,"missingCallbacks":[],"extra":true}`,
	} {
		if _, err := parseAnswer(bad, lines); err == nil {
			t.Errorf("accepted invalid answer %s", bad)
		}
	}
}

func TestAValidMissingCallbackIsNotRejectedForAnIncorrectSummaryCount(t *testing.T) {
	lines := []store.TranscriptLine{{Seq: 1, Speaker: store.SpeakerCustomer,
		Kind: store.TranscriptKindText, Content: map[string]any{"text": "送拖鞋"}}}
	got, err := parseAnswer(`{"expectedCount":0,"missingCallbacks":[{"message":"送拖鞋","evidenceSeqs":[1]}]}`, lines)
	if err != nil || len(got.MissingCallbacks) != 1 {
		t.Fatalf("answer = %+v, err %v", got, err)
	}
}

func TestPromptKeepsBusinessPolicyAndDropsHTTPConfiguration(t *testing.T) {
	raw := json.RawMessage(`{
		"id":"hotel","entry":"hotel","initialNode":"welcome",
		"global":{"persona":{"zh":"酒店前台"},"rules":{"zh":["配送需要登记"]},"alwaysAllowedTools":["take_message"],"voice":"v"},
		"nodes":{"welcome":{"instruction":{"zh":"了解需求"},"tools":["order_lookup"],"transitions":[],"announce":{"zh":"欢迎"}}},
		"tools":{"order_lookup":{"http":{"baseUrl":"https://private.example","headers":{"Authorization":"secret"}}}}
	}`)
	prompt, err := buildPrompt(store.CDR{}, raw, nil, nil, 24000)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"酒店前台", "配送需要登记", "take_message", "了解需求"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q: %s", want, prompt)
		}
	}
	for _, forbidden := range []string{"private.example", "Authorization", "secret", `"voice"`, `"announce"`} {
		if strings.Contains(prompt, forbidden) {
			t.Errorf("prompt contains technical field %q: %s", forbidden, prompt)
		}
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
