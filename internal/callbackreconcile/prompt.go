// SPDX-License-Identifier: Apache-2.0

package callbackreconcile

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

const systemPrompt = `You reconcile callback records after a finished call.
Return one JSON object only, with exactly these fields:
{"expectedCount":0,"missingCallbacks":[{"message":"...","evidenceSeqs":[1],"policyEvidence":"..."}]}.
expectedCount is the final total: existing database callbacks plus missingCallbacks.

Use the published flow policy to decide which caller requests require take_message/callback records.
Only final CUSTOMER TEXT lines are evidence of a caller request. BOT words, system cues, tool calls and tool results are never caller evidence.
A BOT refusal that says an item or service is unavailable, unsupported or will not be provided means that request must not become a callback. Transcript rows can be persisted out of speaking order, so apply a clear refusal even when its BOT row appears just before the matching CUSTOMER final row.
A bot saying that something was recorded is not proof. A tool call without a successful result is not proof.
The database callback list is the source of truth for what was created.
Never invent a room number, quantity, time, name or other fact. Every fact in message must appear in the cited CUSTOMER lines or in call.trustedCallerNumber. When the flow policy requires the fixed caller room in message, use call.trustedCallerNumber exactly.
For every missing callback, policyEvidence must quote the exact concrete item or service text in flowPolicy that authorizes it. For a delivery, policyEvidence must be one exact item from the Deliverable items/可送物品 list, not a generic rule about supported services. Use semantic understanding to match the caller's words to that item, but do not use related, broader, narrower or substitute items. If no concrete list item is semantically equivalent, do not return a callback. For a non-delivery service, quote the exact flowPolicy phrase that explicitly authorizes that service. Never invent or paraphrase policyEvidence.
Merge repetitions of the same request. A later explicit correction replaces the earlier form. A later explicit cancellation removes the request.
Different requested services are separate callbacks. Compare callback content, not only counts.
Return only callbacks that are missing from the supplied database list. Do not ask to update or delete existing callbacks.
Keep each message concise and suitable for an agent's callback work queue.`

type promptInput struct {
	Call struct {
		CallID   string `json:"callId"`
		CallType string `json:"callType"`
		Language string `json:"language"`
		DID      string `json:"did"`
		FlowID   string `json:"flowId"`
		// TrustedCallerNumber is the inbound ANI or outbound customer number as
		// stored by the platform. It is the only caller/room identifier the model
		// may add when the flow renders {slots.caller} into a message.
		TrustedCallerNumber string `json:"trustedCallerNumber"`
		StartedAt           string `json:"startedAt"`
		EndedAt             string `json:"endedAt"`
	} `json:"call"`
	FlowPolicy        any                    `json:"flowPolicy"`
	Transcript        []store.TranscriptLine `json:"transcript"`
	ExistingCallbacks []callbackForPrompt    `json:"existingCallbacks"`
}

type callbackForPrompt struct {
	ID        string `json:"id"`
	Message   string `json:"message"`
	Status    string `json:"status"`
	CreatedAt string `json:"createdAt"`
}

func buildPrompt(cdr store.CDR, flowPolicy json.RawMessage, lines []store.TranscriptLine,
	callbacks []store.Callback, budget int) (string, error) {
	var in promptInput
	in.Call.CallID = cdr.CallID.String()
	in.Call.CallType = cdr.CallType
	in.Call.Language = cdr.Language
	in.Call.DID = cdr.DID
	in.Call.TrustedCallerNumber = trustedCallerNumber(cdr)
	if cdr.FlowID != nil {
		in.Call.FlowID = cdr.FlowID.String()
	}
	in.Call.StartedAt = cdr.StartedAt.Format(timeLayout)
	in.Call.EndedAt = cdr.EndedAt.Format(timeLayout)
	policy, err := policyForPrompt(flowPolicy, in.Call.TrustedCallerNumber)
	if err != nil {
		return "", err
	}
	in.FlowPolicy = policy
	in.Transcript = lines
	for _, cb := range callbacks {
		in.ExistingCallbacks = append(in.ExistingCallbacks, callbackForPrompt{
			ID: cb.ID.String(), Message: cb.Message, Status: cb.Status, CreatedAt: cb.CreatedAt.Format(timeLayout),
		})
	}

	for {
		raw, err := json.Marshal(in)
		if err != nil {
			return "", fmt.Errorf("encode reconciliation prompt: %w", err)
		}
		if budget <= 0 || utf8.RuneCountInString(systemPrompt)+utf8.RuneCount(raw) <= budget {
			return string(raw), nil
		}
		if len(in.Transcript) == 0 {
			return "", errors.New("callback reconciliation prompt does not fit the configured context budget")
		}
		// Keep the end of the call, where corrections and cancellations occur.
		in.Transcript = in.Transcript[1:]
	}
}

func policyForPrompt(raw json.RawMessage, caller string) (map[string]any, error) {
	var spec map[string]json.RawMessage
	if err := json.Unmarshal(raw, &spec); err != nil {
		return nil, fmt.Errorf("decode published flow policy: %w", err)
	}
	out := map[string]any{}
	for _, name := range []string{"id", "entry", "initialNode"} {
		copyJSONField(out, name, spec[name])
	}
	var global map[string]json.RawMessage
	if rawGlobal := spec["global"]; len(rawGlobal) > 0 {
		if err := json.Unmarshal(rawGlobal, &global); err != nil {
			return nil, fmt.Errorf("decode published flow global policy: %w", err)
		}
		selected := map[string]any{}
		for _, name := range []string{"persona", "rules", "alwaysAllowedTools", "closingTarget", "fallbackTarget"} {
			copyJSONField(selected, name, global[name])
		}
		out["global"] = selected
	}
	var nodes map[string]json.RawMessage
	if rawNodes := spec["nodes"]; len(rawNodes) > 0 {
		if err := json.Unmarshal(rawNodes, &nodes); err != nil {
			return nil, fmt.Errorf("decode published flow nodes: %w", err)
		}
		selectedNodes := make(map[string]any, len(nodes))
		for id, rawNode := range nodes {
			var node map[string]json.RawMessage
			if err := json.Unmarshal(rawNode, &node); err != nil {
				return nil, fmt.Errorf("decode published flow node %s: %w", id, err)
			}
			selected := map[string]any{}
			for _, name := range []string{"instruction", "tools", "transitions", "isTerminal", "isCallerNext"} {
				copyJSONField(selected, name, node[name])
			}
			selectedNodes[id] = selected
		}
		out["nodes"] = selectedNodes
	}
	return renderCaller(out, caller).(map[string]any), nil
}

func renderCaller(value any, caller string) any {
	switch typed := value.(type) {
	case string:
		return strings.ReplaceAll(typed, "{slots.caller}", caller)
	case []any:
		for i := range typed {
			typed[i] = renderCaller(typed[i], caller)
		}
		return typed
	case map[string]any:
		for key := range typed {
			typed[key] = renderCaller(typed[key], caller)
		}
		return typed
	default:
		return value
	}
}

func trustedCallerNumber(cdr store.CDR) string {
	if cdr.CallType == "OUTBOUND" {
		return strings.TrimSpace(cdr.ToNumber)
	}
	return strings.TrimSpace(cdr.FromNumber)
}

func copyJSONField(dst map[string]any, name string, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var value any
	if json.Unmarshal(raw, &value) == nil {
		dst[name] = value
	}
}

const timeLayout = "2006-01-02T15:04:05.999999999Z07:00"
