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

const systemPrompt = `You reconcile missing hotel delivery callback records after a finished call.
Return one JSON object only, with exactly these fields:
{"expectedCount":0,"missingCallbacks":[{"message":"...","evidenceSeqs":[1],"policyEvidence":"..."}]}.
expectedCount is the final total: existing database callbacks plus missingCallbacks.

deliverableItems is the complete authoritative list. Return callbacks only for delivery requests semantically equivalent to one concrete item in that list. Never return repairs, complaints, general messages, callback requests or any other non-delivery service.
Only CUSTOMER transcript lines are evidence of a request. BOT lines are context only.
A BOT refusal that says an item or service is unavailable, unsupported or will not be provided means that request must not become a callback. Transcript rows can be persisted out of speaking order, so apply a clear refusal even when its BOT row appears just before the matching CUSTOMER row.
existingCallbackMessages is the source of truth for what was already created. Compare content, not only counts.
Never invent a room number, quantity, time, name or other fact. Every fact in message must appear in the cited CUSTOMER lines or trustedCallerNumber.
For every missing callback, policyEvidence must be one exact item string from deliverableItems. Use semantic understanding, but never use a related, broader, narrower or substitute item.
Every returned message must explicitly describe delivering the requested item, using 送/配送 in Chinese or deliver/bring in English.
Merge repetitions of the same request. A later explicit correction replaces the earlier form. A later explicit cancellation removes the request.
Different requested items are separate callbacks. Return only missing callbacks. Do not ask to update or delete existing callbacks.
Keep each message concise and suitable for an agent's callback work queue.`

type promptInput struct {
	TrustedCallerNumber      string                `json:"trustedCallerNumber"`
	DeliverableItems         []string              `json:"deliverableItems"`
	Transcript               []transcriptForPrompt `json:"transcript"`
	ExistingCallbackMessages []string              `json:"existingCallbackMessages"`
}

type transcriptForPrompt struct {
	Seq     int    `json:"seq"`
	Speaker string `json:"speaker"`
	Text    string `json:"text"`
}

func buildPrompt(cdr store.CDR, flowPolicy json.RawMessage, lines []store.TranscriptLine,
	callbacks []store.Callback, budget int) (string, error) {
	items, err := deliverableItemList(flowPolicy)
	if err != nil {
		return "", err
	}
	in := promptInput{
		TrustedCallerNumber:      trustedCallerNumber(cdr),
		DeliverableItems:         items,
		Transcript:               []transcriptForPrompt{},
		ExistingCallbackMessages: []string{},
	}
	for _, line := range lines {
		if line.Kind != store.TranscriptKindText ||
			(line.Speaker != store.SpeakerCustomer && line.Speaker != store.SpeakerBot) {
			continue
		}
		text := strings.TrimSpace(textOf(line))
		if text == "" {
			continue
		}
		in.Transcript = append(in.Transcript, transcriptForPrompt{
			Seq: line.Seq, Speaker: line.Speaker, Text: text,
		})
	}
	for _, callback := range callbacks {
		in.ExistingCallbackMessages = append(in.ExistingCallbackMessages, callback.Message)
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

func trustedCallerNumber(cdr store.CDR) string {
	if cdr.CallType == "OUTBOUND" {
		return strings.TrimSpace(cdr.ToNumber)
	}
	return strings.TrimSpace(cdr.FromNumber)
}
