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

const systemPrompt = `你负责在通话结束后核对酒店送物回访记录，找出应该创建但尚未创建的送物工单。
只能返回一个 JSON 对象，且字段必须严格如下：
{"expectedCount":0,"missingCallbacks":[{"message":"...","evidenceSeqs":[1],"policyEvidence":"..."}]}.
expectedCount 是最终应有的回访总数，即数据库已有回访数加 missingCallbacks 数量。

deliverableItems 是完整且唯一有效的可送物品清单。只有客户要求配送的物品与清单中的某个具体物品语义等价时，才能返回回访。维修、投诉、普通留言、要求回电以及其他非送物服务一律不得返回。
只有 speaker 为 CUSTOMER 的转写可以作为客户请求证据；BOT 转写只能作为上下文。
如果 BOT 明确表示某个物品或服务没有、不支持、不能提供或不会配送，该请求不得生成回访。转写可能不是按实际说话顺序写入，因此即使拒绝内容出现在对应 CUSTOMER 转写之前，也必须应用该拒绝。
existingCallbackMessages 是数据库已经创建成功的回访，以它为准。必须比较具体内容，不能只比较数量。
不得编造房号、数量、时间、姓名或其他事实。message 中的每个事实都必须来自引用的 CUSTOMER 转写或 trustedCallerNumber。
每个 missingCallbacks 的 policyEvidence 必须原样填写 deliverableItems 中的一个具体物品。可以进行语义理解，但不得使用相关品、上位品、下位品或替代品。
每个返回的 message 必须明确表达配送该物品；中文使用“送”或“配送”，英文使用 deliver 或 bring。
同一请求重复表达时合并；客户后续明确修改时，以后一次为准；客户后续明确取消时，删除该请求。
不同物品分别生成回访。只返回数据库中缺失的回访，不得要求更新或删除已有回访。
message 应简洁，适合作为客服回访工作队列中的任务描述。`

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
