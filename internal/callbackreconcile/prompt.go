// SPDX-License-Identifier: Apache-2.0

package callbackreconcile

import (
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

const systemPrompt = `You reconcile callback records after a finished call.
Return one JSON object only, with exactly these fields:
{"expectedCount":0,"missingCallbacks":[{"message":"...","evidenceSeqs":[1]}]}.
expectedCount is the final total: existing database callbacks plus missingCallbacks.

Use the published flow policy to decide which caller requests require take_message/callback records.
Only final CUSTOMER TEXT lines are evidence of a caller request. BOT words, system cues, tool calls and tool results are never caller evidence.
A bot saying that something was recorded is not proof. A tool call without a successful result is not proof.
The database callback list is the source of truth for what was created.
Merge repetitions of the same request. A later explicit correction replaces the earlier form. A later explicit cancellation removes the request.
Different requested services are separate callbacks. Compare callback content, not only counts.
Return only callbacks that are missing from the supplied database list. Do not ask to update or delete existing callbacks.
Keep each message concise and suitable for an agent's callback work queue.`

type promptInput struct {
	Call struct {
		CallID    string `json:"callId"`
		CallType  string `json:"callType"`
		Language  string `json:"language"`
		DID       string `json:"did"`
		FlowID    string `json:"flowId"`
		StartedAt string `json:"startedAt"`
		EndedAt   string `json:"endedAt"`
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
	if cdr.FlowID != nil {
		in.Call.FlowID = cdr.FlowID.String()
	}
	in.Call.StartedAt = cdr.StartedAt.Format(timeLayout)
	in.Call.EndedAt = cdr.EndedAt.Format(timeLayout)
	policy, err := policyForPrompt(flowPolicy)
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

func policyForPrompt(raw json.RawMessage) (map[string]any, error) {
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
	return out, nil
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
