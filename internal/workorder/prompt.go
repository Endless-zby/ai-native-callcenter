// SPDX-License-Identifier: Apache-2.0

package workorder

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

const (
	PromptVersion = "WORK_ORDER_RECONSTRUCT_V2"
	defaultBudget = 24000
	maxOutput     = 50
	maxMessage    = 1000
)

const systemPrompt = `你负责把一通酒店电话结束后留下的回访重构为正式工单。
只返回一个 JSON 对象，格式必须严格如下：
{"workOrders":[{"message":"...","category":"..."}]}

callbacks 是这通电话最终的全部回访，是待处理需求的唯一来源。transcript 是同一通电话的完整对话（按时间排列，CUSTOMER 是客户，BOT 是机器人）。不要从对话里另造没有进入 callbacks 的需求，不要重新处理机器人已经明确拒绝或业务上不支持的事项。

结合完整对话判断回访中的需求是否仍然有效：
- 客户明确取消，或经过对话确认已经撤销的需求，不生成工单；部分取消只删除取消的部分。
- 客户之后更正的物品、数量、时间或故障信息，以更正后的内容为准。
- 同一需求的重复、同义或拆散表述要合并。
- 将全部有效需求按 category 归类：同一通电话中每个 category 最多生成一张工单。归入同一类别的所有物品、数量、时间、房间和服务细节都必须放进这张工单，不得因为物品不同或需求不同而拆成多张；不同类别可以各自生成一张，不得合并类别，也不得丢弃。
- 机器人自己的询问、建议或客户含糊的回应不等于取消；只有明确的客户取消或经对话确认的取消才排除。
- 保留客户明确说过的物品、数量、时间、房间及故障细节，不编造没说过的事实。最终没有剩余有效需求时可以返回空数组。

每张工单只属于一个 category，必须是以下六个值之一；同一类别的全部有效需求都放在这张工单里：
DELIVERY 送物：送物、送水、毛巾、洗漱用品、拖鞋、被子、借出物品送达等
ROOM_SERVICE 客房服务：保洁打扫、加床、叫醒、洗衣、延迟退房等
FACILITY_REPAIR 设施报修：空调、水电、门锁、电视、排水等故障
COMPLAINT 投诉处理：服务、卫生、噪音、设施不满反馈
BOOKING_INQUIRY 预订咨询：预订确认、房型调整、信息咨询
OTHER 其他：确实不属于以上五类的有效需求
不要使用其他分类值。不要因为无法判断就写成 OTHER；OTHER 只用于内容明确但不属于前五类的需求。

message 应是一条简洁、可直接执行的工单描述，必须完整包含归入该类别的所有有效需求、物品、数量、时间、房间和要求；不要漏项，不要添加系统指令或输出解释。

如果输入包含 previousWorkOrders，它表示此前对话片段已经得到的累计结果。请结合本次 transcript 片段更新这份累计结果，保留没有受到影响的类别工单，更新受影响类别的内容，删除后来取消的需求，把后来出现的同类别需求合并进该类别已有工单，并确保每个类别最多一条，再返回更新后的完整数组。不要只返回本次新增的部分。priorTranscript 仅是紧邻上一段末尾的上下文，用于理解跨段的指代和取消。`

type promptLine struct {
	Seq     int    `json:"seq"`
	Speaker string `json:"speaker"`
	Text    string `json:"text"`
}

type promptInput struct {
	Callbacks          []string      `json:"callbacks"`
	Transcript         []promptLine  `json:"transcript"`
	PreviousWorkOrders []promptDraft `json:"previousWorkOrders,omitempty"`
	PriorTranscript    []promptLine  `json:"priorTranscript,omitempty"`
}

type promptDraft struct {
	Message  string `json:"message"`
	Category string `json:"category"`
}

func buildPromptInput(callbacks []store.Callback, lines []promptLine, previous []promptDraft,
	priorTranscript []promptLine) promptInput {
	messages := make([]string, 0, len(callbacks))
	for _, callback := range callbacks {
		if text := strings.TrimSpace(callback.Message); text != "" {
			messages = append(messages, text)
		}
	}
	return promptInput{
		Callbacks: messages, Transcript: lines, PreviousWorkOrders: previous,
		PriorTranscript: priorTranscript,
	}
}

func promptFits(in promptInput, budget int) bool {
	raw, err := json.Marshal(in)
	if err != nil {
		return false
	}
	return utf8.RuneCountInString(systemPrompt)+utf8.RuneCount(raw) <= budget
}

func transcriptForPrompt(lines []store.TranscriptLine) []promptLine {
	out := make([]promptLine, 0, len(lines))
	for _, line := range lines {
		if line.Kind != store.TranscriptKindText {
			continue
		}
		if line.Speaker != store.SpeakerCustomer && line.Speaker != store.SpeakerBot {
			continue
		}
		text, _ := line.Content["text"].(string)
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		out = append(out, promptLine{Seq: line.Seq, Speaker: line.Speaker, Text: text})
	}
	return out
}

type modelAnswer struct {
	WorkOrders *[]promptDraft `json:"workOrders"`
}

var categorySet = map[string]bool{
	string(store.WorkOrderCategoryDelivery):    true,
	string(store.WorkOrderCategoryRoomService): true,
	string(store.WorkOrderCategoryFacility):    true,
	string(store.WorkOrderCategoryComplaint):   true,
	string(store.WorkOrderCategoryBooking):     true,
	string(store.WorkOrderCategoryOther):       true,
}

// parseWorkOrders validates the closed answer shape and groups drafts by
// category.  Each call keeps at most one work order per category; when the
// model returns several, their distinct messages are joined in order.  Exact
// duplicate drafts are collapsed.  An unknown category, empty message or
// merged message over the limit rejects the answer so the job retries instead
// of writing a misleading or truncated work order.
func parseWorkOrders(raw string) ([]store.WorkOrderDraft, error) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") {
		raw = strings.TrimPrefix(raw, "```json")
		raw = strings.TrimPrefix(raw, "```")
		raw = strings.TrimSuffix(strings.TrimSpace(raw), "```")
	}
	var answer modelAnswer
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&answer); err != nil {
		return nil, fmt.Errorf("decode work order answer: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("work order answer has trailing JSON")
		}
		return nil, fmt.Errorf("decode trailing work order data: %w", err)
	}
	if answer.WorkOrders == nil {
		return nil, errors.New("work order answer is missing workOrders")
	}
	if len(*answer.WorkOrders) > maxOutput {
		return nil, fmt.Errorf("work order answer has %d rows, maximum is %d", len(*answer.WorkOrders), maxOutput)
	}
	seen := make(map[string]bool, len(*answer.WorkOrders))
	byCategory := make(map[string]int, 6)
	out := make([]store.WorkOrderDraft, 0, len(*answer.WorkOrders))
	for _, item := range *answer.WorkOrders {
		message := strings.TrimSpace(item.Message)
		if message == "" {
			return nil, errors.New("work order answer has an empty message")
		}
		if utf8.RuneCountInString(message) > maxMessage {
			return nil, fmt.Errorf("work order message exceeds %d characters", maxMessage)
		}
		if !categorySet[item.Category] {
			return nil, fmt.Errorf("work order answer has unknown category %q", item.Category)
		}
		key := item.Category + "\x00" + message
		if seen[key] {
			continue
		}
		seen[key] = true
		if index, ok := byCategory[item.Category]; ok {
			merged := out[index].Message + "；" + message
			if utf8.RuneCountInString(merged) > maxMessage {
				return nil, fmt.Errorf("merged work order message for category %s exceeds %d characters",
					item.Category, maxMessage)
			}
			out[index].Message = merged
			continue
		}
		byCategory[item.Category] = len(out)
		out = append(out, store.WorkOrderDraft{Message: message, Category: item.Category})
	}
	return out, nil
}

func draftsForPrompt(drafts []store.WorkOrderDraft) []promptDraft {
	out := make([]promptDraft, 0, len(drafts))
	for _, draft := range drafts {
		out = append(out, promptDraft{Message: draft.Message, Category: draft.Category})
	}
	return out
}
