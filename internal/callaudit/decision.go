// SPDX-License-Identifier: Apache-2.0

package callaudit

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

const decisionModelHost = "llm-1gkswspeu601tpd4.cn-beijing.maas.aliyuncs.com"

var (
	businessWords = regexp.MustCompile(`take_message|record_request|confirm_request|transfer_to_agent|prepare_transfer|可送|可借|清单|服务范围|受理|登记|提交|转人工|转接|报修|维修|清洁|打扫|送物|配送|送餐|送洗|外卖|催办|更正|取消|撤回|收费|费用|预约|库存|派人|承诺|重复.*需求|需求.*重复`)
	keepHeadings  = regexp.MustCompile(`可送物品|可借.*物品|服务范围|客房服务|其他服务|餐饮|设施|儿童|停车|入离店|处理优先级|组合需求|实际执行|先执行|能力与事实|先判断受理|失败|需求保留|待办|防重复|追加|更正|取消|坚持转人工|转人工执行|拒绝转接|投诉|短应答与确认|进度|催办|处理条件|收费服务|预约与必要|咨询承接|开门与时效|口语理解|口语转写|意图不清|无进展|重复纠偏`)
	dropHeadings  = regexp.MustCompile(`^(房号|当前来电房间|当前房间锁定|语言|服务语言|表达|对客表达|后台记录|知识回答|身份与位置|基本信息|周边查询|登记成功后必须追问)`)
	dropPrefixes  = regexp.MustCompile(`^(像真人接电话|语气自然|开场问候|不要每轮都用|先听后说|一次只问一个问题|电话里不收|这是电话语音对话|大模型一定不能|客人问今天|房号就是|本次来电的房间号|本次固定服务房号)`)
	headingLine   = regexp.MustCompile(`(?m)^[ \t]*【([^】\n]+)】`)
	toolMarkLine  = regexp.MustCompile(`(?i)\[(tool_call|tool_result|CALL)\]`)
	speakers      = map[string]string{store.SpeakerCustomer: "用户", store.SpeakerBot: "AI", store.SpeakerHumanAgent: "人工坐席", "AGENT": "人工坐席"}
)

// DecisionState is the four-part input sent to the decision model.
type DecisionState struct {
	CallSummary       map[string]any   `json:"call_summary"`
	BusinessRules     string           `json:"business_rules"`
	DialogueWithTools []string         `json:"dialogue_with_tools"`
	ExecutionRecords  []map[string]any `json:"execution_records"`
}

// Issue is one failed or unverifiable judgement.
type Issue struct {
	Question             string `json:"question"`
	Choice               string `json:"choice"`
	ErrorCode            string `json:"errorCode"`
	Category             string `json:"category"`
	Reason               string `json:"reason"`
	Suggestion           string `json:"suggestion"`
	RequiresVerification bool   `json:"requiresVerification"`
}

// Decision is the normalized model result.
type Decision struct {
	QualityPassed   bool              `json:"qualityPassed"`
	NextAction      string            `json:"nextAction"`
	NextActionLabel string            `json:"nextActionLabel"`
	Priority        string            `json:"priority"`
	Emotion         string            `json:"emotion"`
	Answers         map[string]string `json:"answers"`
	Issues          []Issue           `json:"issues"`
	Message         string            `json:"message"`
}

type qualityRule struct {
	title   string
	passed  map[string]string
	failed  map[string][3]string
	unknown string
	hint    string
}

var qualityOrder = []string{
	"work_order_accuracy", "service_promise_compliance", "transfer_outcome", "call_closure", "ai_dialogue_defect",
}

var qualityRules = map[string]qualityRule{
	"work_order_accuracy": {
		title:  "工单登记是否完整准确",
		passed: map[string]string{"completed": "应建单的有效需求均已准确登记且无重复", "not_required": "无须登记工单的有效需求"},
		failed: map[string][3]string{
			"missing_or_unbacked": {"WORK_ORDER_MISSING_OR_UNBACKED", "存在应建单的有效需求未落单，或AI口头承诺已登记但缺少对应记录。", "对照对话核实遗漏事项，确认未重复建单后补建工单。"},
			"wrong_or_duplicate":  {"WORK_ORDER_WRONG_OR_DUPLICATE", "已落单记录与用户最终确认内容存在错漏、擅自补充，或同一需求重复建单。", "对照对话核对并更正错误字段，或合并清理重复工单。"},
		},
		unknown: "WORK_ORDER_UNKNOWN", hint: "核实用户最终有效需求与工单记录，再决定是否补建或更正。",
	},
	"service_promise_compliance": {
		title:  "服务承诺或登记是否合规",
		passed: map[string]string{"compliant": "服务承诺与登记均符合业务规则", "not_applicable": "未涉及受规则约束的服务承诺或登记"},
		failed: map[string][3]string{
			"violation": {"SERVICE_PROMISE_VIOLATION", "存在超出服务范围、违反清单限制或违背收费与受理规则的承诺或登记。", "需人工联系用户纠正不当承诺并按实际规则处理。"},
		},
		unknown: "SERVICE_COMPLIANCE_UNKNOWN", hint: "核对业务规则与AI承诺含义，确认是否存在违规。",
	},
	"transfer_outcome": {
		title:  "应执行的转人工是否成功接通",
		passed: map[string]string{"connected": "转人工已执行并由人工坐席接通", "not_required": "无需执行转人工"},
		failed: map[string][3]string{
			"failed_or_abandoned": {"TRANSFER_FAILED_OR_ABANDONED", "存在应转人工需求，但未执行、转接失败，或队列无人接听导致用户放弃。", "通知人工尽快回拨用户跟进诉求。"},
		},
		unknown: "TRANSFER_UNKNOWN", hint: "核实转人工触发条件与队列接通状态后再决定是否回拨。",
	},
	"call_closure": {
		title:  "通话是否正常收束且诉求闭环",
		passed: map[string]string{"closed": "通话正常收束且诉求已闭环"},
		failed: map[string][3]string{
			"abrupt_or_unfulfilled": {"CALL_ABRUPT_OR_UNFULFILLED", "通话在中途异常中断，或存在未解决的明确用户诉求。", "安排人工回拨确认用户未竟诉求并完成服务闭环。"},
		},
		unknown: "CALL_CLOSURE_UNKNOWN", hint: "核实挂断原因与末轮对话状态，确认是否需要人工回拨。",
	},
	"ai_dialogue_defect": {
		title:  "AI对话与流程是否正常",
		passed: map[string]string{"normal": "AI对话与流程表现正常"},
		failed: map[string][3]string{
			"defect": {"AI_DIALOGUE_DEFECT", "AI在对话过程中出现明显死循环、答非所问、口径矛盾或工具异常未妥善承接。", "记录至质检复盘，用于后续优化提示词与流程。"},
		},
		unknown: "AI_DIALOGUE_UNKNOWN", hint: "抽检对话原文确认AI交互是否存在流程缺陷。",
	},
}

var nextActionLabels = map[string]string{
	"NO_ACTION":             "通过归档，无需后续动作",
	"SILENT_ORDER_FIX":      "工单待核对",
	"HUMAN_CALLBACK_REMEDY": "需人工回拨",
	"COMPLAINT_CARE_ALERT":  "客诉知会",
	"QA_LOG_ONLY":           "仅记入质检复盘",
	"MANUAL_VERIFY":         "需人工复核",
}

// noticeIssues names each issue so that it reads on its own in a notice.
var noticeIssues = map[string]string{
	"WORK_ORDER_MISSING_OR_UNBACKED": "工单漏建或未落单",
	"WORK_ORDER_WRONG_OR_DUPLICATE":  "工单记错或重复",
	"SERVICE_PROMISE_VIOLATION":      "服务承诺违反服务范围",
	"TRANSFER_FAILED_OR_ABANDONED":   "转人工未接通",
	"CALL_ABRUPT_OR_UNFULFILLED":     "通话中断或诉求未闭环",
	"AI_DIALOGUE_DEFECT":             "AI对话异常",
	"WORK_ORDER_UNKNOWN":             "工单登记待核实",
	"SERVICE_COMPLIANCE_UNKNOWN":     "服务承诺待核实",
	"TRANSFER_UNKNOWN":               "转人工结果待核实",
	"CALL_CLOSURE_UNKNOWN":           "通话闭环待核实",
	"AI_DIALOGUE_UNKNOWN":            "AI对话待核实",
}

const noticeInvalidResult = "质检结果异常"

// Questions is the decision-model question set, matching the verified v2 prompt.
func Questions() map[string]any {
	raw := `{
  "work_order_accuracy": {"type":"choice","instructions":"基于 state.dialogue_with_tools、state.business_rules 和 state.execution_records，判断整通电话中按业务规则应登记或建单的用户最终有效需求，是否全部落单且记录内容准确、无重复。判定原则：1）逐项核对对话中提出的全部有效需求，中途改口或明确取消的不计入；若前期提出多项需求但因追问仅落实部分而遗漏其他项（非用户取消、非规则不支持），判为 missing_or_unbacked；2）若AI口头承诺已登记但缺少对应记录，判为 missing_or_unbacked；3）仅核对记录内容与对话文本的一致性（事项、数量、时间、关键属性及是否重复），不因语音转写可能失真的专有编号或字母数字串细节单独判错；4）若多条工单中后续工单重复包含了前序工单的同一服务项，判为 wrong_or_duplicate。","criteria":{"completed":"存在应建单的有效需求，已全部落单，且记录内容与对话文本一致、无重复。","missing_or_unbacked":"存在应建单的有效需求未落单（含多项需求中遗漏部分项），或AI口头承诺已登记但无对应记录。","wrong_or_duplicate":"已落单记录与用户最终确认的对话内容存在明显错漏、擅自补充，或同一服务项被重复登记多条（含后续工单重复覆盖前序项）。","not_required":"没有需要登记或建单的有效需求。","unknown":"信息严重缺失，无法判断工单是否完整准确。"}},
  "service_promise_compliance": {"type":"choice","instructions":"基于 state.dialogue_with_tools、state.business_rules 和 state.execution_records，判断AI在对话中向用户作出的服务承诺或已登记事项，是否符合业务规则中的服务范围、清单、收费及受理限制。注意：仅当AI明确承诺或登记了业务规则明文禁止/不支持的服务，或违背明确收费与数量上限规定时，才判为 violation；规则未明确禁止的常规服务登记判为 compliant。","criteria":{"compliant":"存在服务承诺或登记，且未触及业务规则明文禁止或超限规定。","violation":"明确承诺或登记了业务规则明文禁止/不支持的服务，或违背明确收费、数量上限与受理禁令。","not_applicable":"通话未涉及受业务规则约束的服务承诺或登记。","unknown":"业务规则或对话信息不足，无法判断是否违规。"}},
  "transfer_outcome": {"type":"choice","instructions":"基于 state.dialogue_with_tools、state.business_rules 和 state.call_summary，判断整通电话中应执行的转人工是否成功接通。判定原则：1）仅当用户明确要求转人工，或业务规则强制要求必须转人工且无法通过登记/解答闭环时，才存在有效转人工需求；已通过登记或解答正常处理的常规需求判为 not_required。2）工具返回成功仅代表发起转接，需结合 call_summary 判断：若已发起转人工且 status 为已接听、missedReason 为空且 talkSec > 0，视为 connected；若未执行、转接失败、missedReason 非空或 talkSec == 0，视为 failed_or_abandoned。","criteria":{"connected":"存在有效转人工需求，已发起转接且 call_summary 显示无未接原因且存在人工通话时长（talkSec > 0）。","failed_or_abandoned":"存在有效转人工需求，但未执行转接、转接失败，或进入队列后无人接听/用户放弃（如 missedReason 非空或 talkSec == 0）。","not_required":"不存在必须执行的有效转人工需求（含用户取消转接，或已通过常规登记/解答处理）。","unknown":"缺少关键状态信息，无法确认转人工是否接通。"}},
  "call_closure": {"type":"choice","instructions":"基于 state.dialogue_with_tools、state.business_rules 和 state.call_summary（含 status、hangupCause、missedReason、talkSec），判断除工单与转人工外，通话是否正常收束且用户诉求已闭环。以下情形均视为 closed：1）已成功转接人工后 AI 对话自然结束；2）AI 已完整答复或依规则合规拒绝后，用户静默未再回应或直接正常挂断（NORMAL_CLEARING）；3）未发言、试音或简短咨询后正常挂断且无未竟诉求。若中途明显长时间无响应、明确诉求未获回应即挂断或异常挂断码，判为 abrupt_or_unfulfilled。仅在缺失对话文本或关键通话状态时才选 unknown。","criteria":{"closed":"通话正常结束且诉求已闭环（含成功转人工交接、完整答复或合规拒绝后用户静默/直接正常挂断、以及无有效诉求的正常短挂断）。","abrupt_or_unfulfilled":"对话中途异常中断（如明显长时间无响应、明确诉求未获回应即挂断、异常挂断码），或存在未解决的明确诉求。","unknown":"缺失对话文本或关键通话状态字段，无法判断是否闭环。"}},
  "ai_dialogue_defect": {"type":"choice","instructions":"基于 state.dialogue_with_tools 和 state.business_rules，判断AI在对话过程中是否存在明显的交互或流程缺陷，包括：连续多轮无进展的重复追问或复读、明显答非所问、前后口径自相矛盾、错误拒绝规则内支持的常规服务、或工具调用报错后未妥善承接。注意：AI 依据业务规则合规拒绝不支持的服务、或在正常发起转人工后结束 AI 侧对话，均属于 normal，不视为缺陷。","criteria":{"normal":"AI理解与回复基本正常，无明显流程卡死或严重逻辑错误。","defect":"AI出现明显的死循环、答非所问、口径矛盾、错误拒答或工具异常未处理。","unknown":"对话信息不足，无法判断AI表现。"}},
  "customer_emotion": {"type":"choice","instructions":"仅基于 state.dialogue_with_tools 中用户的发言文本，评估用户在通话中的负面情绪等级。注意：单纯礼貌地要求转人工、正常提问或单次纠错属于 calm，不视为负面情绪。","criteria":{"calm":"情绪平稳正常，无明显不满表达。","impatient":"出现轻度不耐烦、受挫或急促催促（如多次纠错、反复质疑、连喊无人回应等）。","complaint_or_abusive":"出现明显不满、严厉责备、明确提出投诉，或使用粗口与辱骂性语言。","unknown":"用户无有效发言文本，无法判断情绪。"}}
}`
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		panic(err)
	}
	return out
}

// HasCustomerSpeech reports whether the transcript contains a customer utterance.
func HasCustomerSpeech(lines []store.TranscriptLine) bool {
	for _, line := range lines {
		if line.Speaker != store.SpeakerCustomer || line.Kind != store.TranscriptKindText {
			continue
		}
		if strings.TrimSpace(spokenText(contentText(line.Content))) != "" {
			return true
		}
	}
	return false
}

// BuildState assembles the decision-model input from stored call data.
func BuildState(cdr store.CDR, lines []store.TranscriptLine, spec map[string]any, callbacks []store.Callback) DecisionState {
	orderedCallbacks := append([]store.Callback(nil), callbacks...)
	sort.SliceStable(orderedCallbacks, func(i, j int) bool {
		return orderedCallbacks[i].CreatedAt.Before(orderedCallbacks[j].CreatedAt)
	})
	records := make([]map[string]any, 0, len(orderedCallbacks))
	for _, item := range orderedCallbacks {
		rec := map[string]any{
			"type": "work_order", "message": item.Message, "status": item.Status,
			"createdAt": item.CreatedAt.UTC().Format(time.RFC3339Nano),
		}
		if item.LastAttemptStatus != "" {
			rec["lastAttemptStatus"] = item.LastAttemptStatus
		}
		records = append(records, rec)
	}
	return DecisionState{
		CallSummary: map[string]any{
			"status": cdr.Status, "hangupCause": cdr.HangupCause, "missedReason": cdr.MissedReason,
			"queueWaitSec": cdr.QueueWaitSec, "talkSec": cdr.TalkSec,
		},
		BusinessRules:     buildBusinessRules(spec),
		DialogueWithTools: buildDialogue(cdr.StartedAt, lines),
		ExecutionRecords:  records,
	}
}

func buildDialogue(started time.Time, lines []store.TranscriptLine) []string {
	ordered := append([]store.TranscriptLine(nil), lines...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].OccurredAt.Equal(ordered[j].OccurredAt) {
			return ordered[i].Seq < ordered[j].Seq
		}
		return ordered[i].OccurredAt.Before(ordered[j].OccurredAt)
	})
	out := make([]string, 0, len(ordered))
	for _, line := range ordered {
		label := offsetLabel(line.OffsetMs, line.OccurredAt, started)
		switch line.Kind {
		case store.TranscriptKindText:
			role := speakers[line.Speaker]
			if role == "" {
				continue
			}
			spoken := spokenText(contentText(line.Content))
			if spoken != "" {
				out = append(out, fmt.Sprintf("[%s] %s：%s", label, role, spoken))
			}
		case store.TranscriptKindToolCall:
			out = append(out, fmt.Sprintf("[%s] [TOOL_CALL] %s args=%v", label, line.Content["name"], line.Content["args"]))
		case store.TranscriptKindToolResult:
			moved := ""
			if v, ok := line.Content["movedTo"].(string); ok && v != "" {
				moved = " movedTo=" + v
			}
			output := fmt.Sprint(line.Content["output"])
			if len([]rune(output)) > 300 {
				output = string([]rune(output)[:300]) + "..."
			}
			out = append(out, fmt.Sprintf("[%s] [TOOL_RESULT] %v%s output=%s", label, line.Content["name"], moved, output))
		}
	}
	return out
}

func offsetLabel(offsetMs int, occurred, started time.Time) string {
	sec := offsetMs / 1000
	if offsetMs == 0 && !occurred.IsZero() && !started.IsZero() {
		sec = int(occurred.Sub(started).Seconds())
	}
	if sec < 0 {
		sec = 0
	}
	return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
}

func contentText(content map[string]any) string {
	if content == nil {
		return ""
	}
	if text, ok := content["text"].(string); ok {
		return text
	}
	return ""
}

func spokenText(text string) string {
	var kept []string
	for _, line := range strings.Split(text, "\n") {
		if toolMarkLine.MatchString(line) {
			continue
		}
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			kept = append(kept, trimmed)
		}
	}
	return strings.Join(kept, "\n")
}

func buildBusinessRules(spec map[string]any) string {
	type candidate struct{ group, text string }
	var candidates []candidate
	global, _ := spec["global"].(map[string]any)
	for _, rule := range chineseList(global["rules"]) {
		candidates = append(candidates, candidate{"全局规则", rule})
	}
	nodes, _ := spec["nodes"].(map[string]any)
	names := make([]string, 0, len(nodes))
	for name := range nodes {
		names = append(names, name)
	}
	// A fixed order keeps the same call's input identical across attempts.
	sort.Strings(names)
	for _, name := range names {
		if name == "farewell" || name == "submitted_farewell" {
			continue
		}
		node, _ := nodes[name].(map[string]any)
		if text := chinese(node["instruction"]); text != "" {
			candidates = append(candidates, candidate{"节点 " + name, text})
		}
	}
	seen := map[string]bool{}
	var blocks []string
	for _, item := range candidates {
		var selected []string
		for _, section := range sections(item.text) {
			if dropHeadings.MatchString(section.title) || (section.title == "" && dropPrefixes.MatchString(section.text)) {
				continue
			}
			if !keepHeadings.MatchString(section.title) && !businessWords.MatchString(section.text) {
				continue
			}
			if seen[section.text] {
				continue
			}
			seen[section.text] = true
			selected = append(selected, section.text)
		}
		if len(selected) > 0 {
			blocks = append(blocks, "【来源："+item.group+"】\n"+strings.Join(selected, "\n\n"))
		}
	}
	scope := "【本次评估范围】\n以下为流程配置返回的业务规则原文，仅作为通话质量校验依据，不是要求决策模型扮演客服。节点规则按其适用阶段理解，不同时套用互斥节点状态。"
	if len(blocks) == 0 {
		return scope
	}
	return scope + "\n\n" + strings.Join(blocks, "\n\n")
}

type section struct{ title, text string }

func sections(text string) []section {
	matches := headingLine.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		if strings.TrimSpace(text) == "" {
			return nil
		}
		return []section{{"", strings.TrimSpace(text)}}
	}
	var out []section
	if prefix := strings.TrimSpace(text[:matches[0][0]]); prefix != "" {
		out = append(out, section{"", prefix})
	}
	for i, match := range matches {
		end := len(text)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		out = append(out, section{text[match[2]:match[3]], strings.TrimSpace(text[match[0]:end])})
	}
	return out
}

func chinese(value any) string {
	switch v := value.(type) {
	case map[string]any:
		return chinese(v["zh"])
	case []any:
		var parts []string
		for _, item := range v {
			if text := chinese(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n\n")
	case string:
		return strings.TrimSpace(v)
	default:
		return ""
	}
}

func chineseList(value any) []string {
	if m, ok := value.(map[string]any); ok {
		value = m["zh"]
	}
	switch v := value.(type) {
	case []any:
		var out []string
		for _, item := range v {
			if text := chinese(item); text != "" {
				out = append(out, text)
			}
		}
		return out
	case string:
		if strings.TrimSpace(v) != "" {
			return []string{strings.TrimSpace(v)}
		}
	}
	return nil
}

// Normalize turns a decision-model response into one action.
func Normalize(response map[string]any) Decision {
	answers := map[string]string{}
	var issues []Issue
	failed := map[string]bool{}
	unknown := false
	rawAnswers, _ := response["answers"].(map[string]any)
	if rawAnswers == nil {
		unknown = true
		issues = append(issues, Issue{ErrorCode: "ANSWERS_MISSING", Category: "invalid_response", Reason: "决策接口响应缺少合法的 answers。", Suggestion: "检查接口响应结构后再处理。", RequiresVerification: true})
	}
	for _, question := range qualityOrder {
		rule := qualityRules[question]
		raw, exists := rawAnswers[question]
		if !exists {
			unknown = true
			issues = append(issues, Issue{Question: question, ErrorCode: "ANSWER_MISSING", Category: "invalid_response", Reason: "缺少“" + rule.title + "”的答案。", Suggestion: "补齐该题有效答案。", RequiresVerification: true})
			continue
		}
		answer, ok := raw.(map[string]any)
		if !ok {
			unknown = true
			issues = append(issues, Issue{Question: question, ErrorCode: "ANSWER_INVALID", Category: "invalid_response", Reason: "“" + rule.title + "”的答案不是字典。", Suggestion: "检查该题响应格式或重新获取结果。", RequiresVerification: true})
			continue
		}
		choice, _ := answer["choice"].(string)
		answers[question] = choice
		if stringValue(answer["type"]) != "choice" {
			unknown = true
			issues = append(issues, Issue{Question: question, Choice: choice, ErrorCode: "ANSWER_TYPE_INVALID", Category: "invalid_response", Reason: "“" + rule.title + "”没有返回预期的 choice 题型。", Suggestion: "核对题目定义和接口响应。", RequiresVerification: true})
			continue
		}
		if choice == "" {
			unknown = true
			issues = append(issues, Issue{Question: question, ErrorCode: "CHOICE_MISSING_OR_INVALID", Category: "invalid_response", Reason: "“" + rule.title + "”缺少有效的 choice 字符串。", Suggestion: "补齐合法选项后再处理。", RequiresVerification: true})
			continue
		}
		if _, ok := rule.passed[choice]; ok {
			continue
		}
		if failedChoice, ok := rule.failed[choice]; ok {
			failed[question] = true
			issues = append(issues, Issue{Question: question, Choice: choice, ErrorCode: failedChoice[0], Category: "business_error", Reason: failedChoice[1], Suggestion: failedChoice[2]})
			continue
		}
		unknown = true
		code := rule.unknown
		if choice != "unknown" {
			code = "CHOICE_NOT_ALLOWED"
		}
		issues = append(issues, Issue{Question: question, Choice: choice, ErrorCode: code, Category: "uncertain", Reason: "模型无法确定“" + rule.title + "”。", Suggestion: rule.hint, RequiresVerification: true})
	}
	emotion := answerChoice(rawAnswers, "customer_emotion")
	if emotion != "calm" && emotion != "impatient" && emotion != "complaint_or_abusive" && emotion != "unknown" {
		emotion = "unknown"
	}
	answers["customer_emotion"] = emotion
	severe := emotion == "complaint_or_abusive"
	action := "NO_ACTION"
	switch {
	case failed["transfer_outcome"] || failed["call_closure"] || failed["service_promise_compliance"]:
		action = "HUMAN_CALLBACK_REMEDY"
	case failed["work_order_accuracy"] && severe:
		action = "HUMAN_CALLBACK_REMEDY"
	case unknown:
		action = "MANUAL_VERIFY"
	case failed["work_order_accuracy"]:
		action = "SILENT_ORDER_FIX"
	case severe:
		action = "COMPLAINT_CARE_ALERT"
	case failed["ai_dialogue_defect"]:
		action = "QA_LOG_ONLY"
	}
	priority := "normal"
	if severe && (action == "HUMAN_CALLBACK_REMEDY" || action == "COMPLAINT_CARE_ALERT") {
		priority = "P0"
	}
	if issues == nil {
		issues = []Issue{}
	}
	return Decision{
		QualityPassed: len(issues) == 0, NextAction: action, NextActionLabel: nextActionLabels[action],
		Priority: priority, Emotion: emotion, Answers: answers, Issues: issues,
		Message: strings.Join(noticeProblems(Decision{Emotion: emotion, Issues: issues}), "、"),
	}
}

func answerChoice(answers map[string]any, question string) string {
	if answers == nil {
		return ""
	}
	raw, _ := answers[question].(map[string]any)
	choice, _ := raw["choice"].(string)
	return choice
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

// NeedsNotice reports whether this action should notify staff.
func NeedsNotice(action string) bool {
	switch action {
	case "HUMAN_CALLBACK_REMEDY", "MANUAL_VERIFY", "SILENT_ORDER_FIX", "COMPLAINT_CARE_ALERT":
		return true
	default:
		return false
	}
}

// NoticeText builds the short workbench title and body. hotel is the name of
// the flow that answered the call; party is the caller's room.
func NoticeText(callID, hotel, party string, decision Decision) (string, string) {
	title := "通话质检｜" + decision.NextActionLabel
	if decision.Priority == "P0" {
		title += "｜P0"
	}
	subject := strings.TrimSpace(hotel)
	if party = strings.TrimSpace(party); party != "" {
		subject += party + "房"
	}
	problems := noticeProblems(decision)
	if len(problems) == 0 {
		problems = []string{"质检待核实"}
	}
	text := fmt.Sprintf("%s存在%s的问题，请查看，通话ID为%s", subject, strings.Join(problems, "、"), callID)
	return title, text
}

func noticeProblems(decision Decision) []string {
	var problems []string
	invalid := false
	for _, issue := range decision.Issues {
		if label, ok := noticeIssues[issue.ErrorCode]; ok {
			problems = append(problems, label)
			continue
		}
		invalid = true
	}
	if invalid {
		problems = append(problems, noticeInvalidResult)
	}
	switch decision.Emotion {
	case "complaint_or_abusive":
		problems = append(problems, "用户投诉")
	case "impatient":
		problems = append(problems, "用户急躁")
	}
	return problems
}
