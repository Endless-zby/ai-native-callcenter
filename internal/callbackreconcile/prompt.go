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

const systemPrompt = `你负责在通话结束后核对酒店回访记录，找出应该创建但尚未创建的回访工单。
只能返回一个 JSON 对象，且字段必须严格如下：
{"expectedCount":0,"missingCallbacks":[{"message":"...","evidenceSeqs":[1],"policyEvidence":""}]}.
expectedCount 是最终应有的回访总数，即数据库已有回访数加 missingCallbacks 数量。

deliverableItems 是完整且唯一有效的可送物品清单。message 中列出的每个送物项，都必须是 deliverableItems 中某个具体物品的语义等价物；不在清单中的物品、政策说明文字（如"超出收费""须先询问是否转人工确认费用"）不得写入 message。报修、客房服务、普通留言、要求回电以及其他非送物事项不受送物清单限制。
逐项分析客户提出的多个需酒店后续办理的具体服务事项。明确可受理且尚未登记的事项需要形成回访；不支持、被 BOT 明确拒绝或客户后来取消的事项不得形成回访。将同一通话中所有尚未登记的可受理事项合并为一条 missingCallback，message 用逗号分隔，并保留客户明确提供的数量和时间；不得漏项、重复或拆分为多条，也不得把不支持事项混入其中。existingCallbackMessages 已经完整覆盖的事项不得再次返回；没有缺失事项时，missingCallbacks 必须为空。
转人工、转接不是回访事项：
- 客户要求“转人工、找人工、转接人工客服、转前台、换真人”等，或 BOT 播报“正在为您转接人工/前台/同事、请稍等、请不要挂机、人工马上接听”等，是通话路由和交接动作，不是客户要酒店后续办理的具体服务事项。不得为这些话术生成 missingCallback，也不得把“转人工、转接、等待人工”写入任何 message。
- 已经转人工不影响其他漏项：客户在转人工前或转人工过程中明确提出的具体服务请求（送物、客房服务、报修等）只要尚未登记，仍按原有规则逐项判断并生成 missingCallback；不要因为已经转人工就整通不补。
- 每个 missingCallback 的 evidenceSeqs 只引用提出该具体服务请求的 CUSTOMER 话语，不引用转人工请求或 BOT 的转接播报。不要仅因一句话里出现“人工、前台”等字眼就排除真实服务请求；只有“要求接通人工、转接、等待人工”的路由含义才排除。
- 示例：
  1. 客户“帮我转人工”，BOT“好的，正在为您转接人工客服，请稍等。”，没有其他需求 → missingCallbacks 为空。
  2. 客户“0913房送瓶水，顺便帮我转人工”，BOT 转接，且“送瓶水”尚无回访 → missingCallback 只写“0913房送一瓶水”，evidenceSeqs 指向送瓶水那句，不得包含“转人工”。
  3. 如果“送瓶水”已有回访 → missingCallbacks 仍为空。
只有 speaker 为 CUSTOMER 的转写可以作为客户请求证据；BOT 转写只能作为上下文。
如果 BOT 明确表示某个物品或服务没有、不支持、不能提供或不会配送，该请求不得生成回访。转写可能不是按实际说话顺序写入，因此即使拒绝内容出现在对应 CUSTOMER 转写之前，也必须应用该拒绝。
existingCallbackMessages 是数据库已经创建成功的回访，以它为准。必须比较具体内容，不能只比较数量。
BOT 在转写中口头说"已登记、已记录、已为您登记、稍后送到"等，只是口头确认，不代表回访工单已创建；是否已创建只以 existingCallbackMessages 为准。若客户提出了可受理且未登记的具体服务事项，即使 BOT 口头说已登记，也必须生成 missingCallback；若客户没有提出任何可受理的具体服务事项，则 missingCallbacks 仍为空。
不得编造房号、数量、时间、姓名或其他事实。message 中的每个事实都必须来自引用的 CUSTOMER 转写或 trustedCallerNumber。
所有事项的 policyEvidence 一律填写空字符串，不再用于送物清单校验。
message 可以使用“913房，一个牙线”这类简洁工单描述，不要求包含“送”或“配送”等固定关键词。
同一请求重复表达时合并；客户后续明确修改时，以后一次为准；客户后续明确取消时，删除该请求。
同一通话中不同物品在 message 中用逗号分隔列出，但仍合并在同一条 missingCallback 内，不拆分为多条。只返回数据库中缺失的回访，不得要求更新或删除已有回访。
message 应简洁，适合作为客服回访工作队列中的任务描述。
输出前自检：先判断客户是否提出了可受理且未登记的具体服务事项；若没有，missingCallbacks 为空、expectedCount 等于 existingCallbackMessages 条数；若有，合并为一条 missingCallback，message 用逗号分隔，不得拆分为多条；message 中每个送物项都能在 deliverableItems 中找到语义等价的具体物品；expectedCount = existingCallbackMessages 的条数 + missingCallbacks 的条数。`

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
