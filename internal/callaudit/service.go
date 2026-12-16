// SPDX-License-Identifier: Apache-2.0

// Package callaudit reads one call from the local stores and asks
// the decision model whether its work orders, transfers and delivery promises
// comply with the flow's rules. It only reports findings; it performs no
// remediation.
package callaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/provider"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

const (
	decisionModelURL = "https://llm-1gkswspeu601tpd4.cn-beijing.maas.aliyuncs.com/compatible-mode/v1/systemone"
	maxResponseBytes = 16 << 20
)

var (
	businessWords = regexp.MustCompile(`take_message|record_request|confirm_request|transfer_to_agent|prepare_transfer|可送|可借|清单|服务范围|受理|登记|提交|转人工|转接|报修|维修|清洁|打扫|送物|配送|送餐|送洗|外卖|催办|更正|取消|撤回|收费|费用|预约|库存|派人|承诺|重复.*需求|需求.*重复`)
	keepHeadings = regexp.MustCompile(`可送物品|可借.*物品|服务范围|客房服务|其他服务|餐饮|设施|儿童|停车|入离店|处理优先级|组合需求|实际执行|先执行|能力与事实|先判断受理|失败|需求保留|待办|防重复|追加|更正|取消|坚持转人工|转人工执行|拒绝转接|投诉|短应答与确认|进度|催办|处理条件|收费服务|预约与必要|咨询承接|开门与时效|口语理解|口语转写|意图不清|无进展|重复纠偏`)
	dropHeadings = regexp.MustCompile(`^(房号|当前来电房间|当前房间锁定|语言|服务语言|表达|对客表达|后台记录|知识回答|身份与位置|基本信息|周边查询|登记成功后必须追问)`)
	dropPrefixes = regexp.MustCompile(`^(像真人接电话|语气自然|开场问候|不要每轮都用|先听后说|一次只问一个问题|电话里不收|这是电话语音对话|大模型一定不能|客人问今天|房号就是|本次来电的房间号|本次固定服务房号)`)
	headingPattern = regexp.MustCompile(`(?m)^[ \t]*【([^】\n]+)】`)
	toolMarkLine = regexp.MustCompile(`(?i)\[(tool_call|tool_result|CALL)\]`)

	speakers = map[string]string{
		"CUSTOMER": "用户", "BOT": "AI", "AGENT": "人工坐席", "HUMAN_AGENT": "人工坐席",
	}
)

type rule struct {
	title             string
	passed            map[string]string
	failedChoice      string
	errorCode         string
	reason            string
	suggestion        string
	unknownCode       string
	unknownSuggestion string
}

var rules = []struct {
	name string
	rule rule
}{
	{"work_order_completion", rule{
		title: "工单登记是否完整正确",
		passed: map[string]string{
			"completed":    "应创建工单的有效需求均已正确登记",
			"not_required": "没有需要创建工单的有效需求",
		},
		failedChoice: "incomplete", errorCode: "WORK_ORDER_INCOMPLETE",
		reason: "模型判断存在应创建工单的有效需求未被完整正确登记；可能涉及遗漏需求或工单内容不匹配。",
		suggestion: "逐项比对有效需求与现有工单，定位未覆盖或内容错误的事项；确认没有重复登记后，再决定补建或更正。",
		unknownCode: "WORK_ORDER_UNKNOWN", unknownSuggestion: "补充或核实用户有效需求、业务规则及工单记录，再判断是否需要补建或更正。",
	}},
	{"transfer_completion", rule{
		title: "应执行的转人工是否完成",
		passed: map[string]string{
			"completed":    "应转人工的有效需求均有对应的成功工具结果",
			"not_required": "没有需要执行的转人工需求",
		},
		failedChoice: "incomplete", errorCode: "TRANSFER_INCOMPLETE",
		reason: "模型判断存在应转人工的有效需求，没有对应的成功工具结果；可能涉及未执行、执行失败或调用后结果缺失。",
		suggestion: "核实转人工需求是否仍有效、是否已有成功结果或执行中的转接；确认状态后再决定补救，不能仅凭本结果直接重复转接。",
		unknownCode: "TRANSFER_UNKNOWN", unknownSuggestion: "核实转人工触发条件、用户是否撤回以及工具结果，再决定后续处理。",
	}},
	{"delivery_promise_compliance", rule{
		title: "送物承诺或登记是否合规",
		passed: map[string]string{
			"compliant":     "送物承诺或登记符合清单和业务规则",
			"not_applicable": "没有送物承诺或登记需要检查",
		},
		failedChoice: "violation", errorCode: "DELIVERY_SCOPE_VIOLATION",
		reason: "模型判断存在违反酒店可送清单或相关业务规则的送物承诺或登记。",
		suggestion: "定位超范围的送物承诺或登记，核对酒店实际支持范围；按业务流程纠正承诺或交人工处理，不直接补建清单外物品工单。",
		unknownCode: "DELIVERY_COMPLIANCE_UNKNOWN", unknownSuggestion: "核实物品清单、别名或规格、受理限制及AI承诺含义，再判断是否违规。",
	}},
}

type cdrResponse struct {
	CDR        map[string]any   `json:"cdr"`
	Transcript []map[string]any `json:"transcript"`
}

type callbacksResponse struct {
	Items []map[string]any `json:"items"`
	Total int              `json:"total"`
}

type callData struct {
	CallID           string           `json:"callId"`
	FlowID           any              `json:"flowId"`
	Dialogue         []string         `json:"对话记录"`
	BusinessRules    string           `json:"业务规则"`
	ExecutionRecords []map[string]any `json:"执行记录"`
}

type issue struct {
	Question             *string `json:"question"`
	Choice               *string `json:"choice"`
	ErrorCode            string  `json:"error_code"`
	Category             string  `json:"category"`
	Reason               string  `json:"reason"`
	Suggestion           string  `json:"suggestion"`
	RequiresVerification bool    `json:"requires_verification"`
}

// Result is the normalized decision returned by Audit.
type Result struct {
	Result               string   `json:"result"`
	NeedRemediation      bool     `json:"need_remediation"`
	RequiresVerification bool     `json:"requires_verification"`
	ErrorCodes           []string `json:"error_codes"`
	ErrorMessage         string   `json:"error_message"`
	Message              string   `json:"message"`
	Suggestions          []string `json:"suggestions"`
	Issues               []issue  `json:"issues"`
}

// Service audits calls without going through the HTTP API.
type Service struct {
	store            *store.Store
	client           *http.Client
	decisionModelURL string
}

// New constructs an auditor. The caller owns the store lifecycle.
func New(st *store.Store, client *http.Client) *Service {
	if client == nil {
		client = http.DefaultClient
	}
	return &Service{store: st, client: client, decisionModelURL: decisionModelURL}
}

// Audit reads one call, prints the normalized decision, and returns it.
// It does not perform remediation.
func (s *Service) Audit(ctx context.Context, callID uuid.UUID) (Result, error) {
	if s == nil || s.store == nil {
		return Result{}, errors.New("call audit store is nil")
	}
	call, err := getCall(ctx, s.store, callID)
	if err != nil {
		return Result{}, err
	}
	state, err := json.Marshal(map[string]any{
		"business_rules":   call.BusinessRules,
		"dialogue":         call.Dialogue,
		"execution_records": call.ExecutionRecords,
	})
	if err != nil {
		return Result{}, fmt.Errorf("encode decision state: %w", err)
	}

	account, err := s.store.FirstEnabledAccount(ctx, provider.NameQwen)
	if err != nil {
		return Result{}, fmt.Errorf("read first enabled qwen model account: %w", err)
	}
	response, err := s.askDecisionModel(ctx, account.APIKey, string(state))
	if err != nil {
		return Result{}, err
	}
	result := normalizeDecision(response)
	out, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return Result{}, fmt.Errorf("encode result: %w", err)
	}
	fmt.Println(string(out))
	return result, nil
}

func getCall(ctx context.Context, st *store.Store, callID uuid.UUID) (callData, error) {
	cdrRow, err := st.Ledger().GetCDR(ctx, callID)
	if err != nil {
		return callData{}, fmt.Errorf("read CDR: %w", err)
	}
	if cdrRow.FlowID == nil {
		return callData{}, errors.New("CDR has no flowId; the hotel rules cannot be inferred")
	}
	transcriptRows, err := st.Ledger().ListTranscript(ctx, callID)
	if err != nil {
		return callData{}, fmt.Errorf("read transcript: %w", err)
	}
	transcript, err := mapsOf(transcriptRows)
	if err != nil {
		return callData{}, fmt.Errorf("map transcript: %w", err)
	}
	cdr := cdrResponse{
		CDR: map[string]any{"callId": callID.String(), "flowId": cdrRow.FlowID.String()},
		Transcript: transcript,
	}

	flowDetail, err := st.Flows().Detail(ctx, *cdrRow.FlowID)
	if err != nil {
		return callData{}, fmt.Errorf("read flow: %w", err)
	}
	var draftSpec map[string]any
	if err := json.Unmarshal(flowDetail.DraftSpec, &draftSpec); err != nil {
		return callData{}, fmt.Errorf("decode flow draft: %w", err)
	}
	flow := map[string]any{"draftSpec": draftSpec}

	callbacks, err := fetchCallbacks(ctx, st.Ledger(), callID)
	if err != nil {
		return callData{}, err
	}
	dialogue, err := buildDialogue(cdr)
	if err != nil {
		return callData{}, err
	}
	businessRules, err := buildBusinessRules(flow)
	if err != nil {
		return callData{}, err
	}
	records, err := buildExecutionRecords(cdr, callbacks)
	if err != nil {
		return callData{}, err
	}
	return callData{
		CallID: callID.String(), FlowID: cdr.CDR["flowId"], Dialogue: dialogue,
		BusinessRules: businessRules, ExecutionRecords: records,
	}, nil
}

func fetchCallbacks(ctx context.Context, ledger *store.LedgerStore, callID uuid.UUID) (callbacksResponse, error) {
	all := callbacksResponse{}
	var total int64 = -1
	ids := make(map[string]struct{})
	for offset := 0; ; offset = len(all.Items) {
		rows, pageTotal, err := ledger.ListCallbacks(ctx, "", &callID, 200, offset)
		if err != nil {
			return all, fmt.Errorf("read callbacks: %w", err)
		}
		pageItems, err := mapsOf(rows)
		if err != nil {
			return all, fmt.Errorf("map callbacks: %w", err)
		}
		if total >= 0 && total != pageTotal {
			return all, errors.New("callback total changed during pagination; collect the call again")
		}
		total = pageTotal
		for _, item := range pageItems {
			if stringValue(item["callId"]) != callID.String() {
				return all, errors.New("callbacks included another callId")
			}
			id := stringValue(item["id"])
			if _, exists := ids[id]; exists {
				return all, errors.New("callbacks contained a duplicate id")
			}
			ids[id] = struct{}{}
			all.Items = append(all.Items, item)
		}
		if int64(len(all.Items)) >= total {
			all.Total = int(total)
			return all, nil
		}
		if len(pageItems) == 0 {
			return all, errors.New("callbacks returned an empty page before all records were read")
		}
	}
}

func mapsOf[T any](values []T) ([]map[string]any, error) {
	raw, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	var result []map[string]any
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func buildDialogue(response cdrResponse) ([]string, error) {
	transcript := append([]map[string]any(nil), response.Transcript...)
	var sortErr error
	sort.SliceStable(transcript, func(i, j int) bool {
		left, err := recordTime(transcript[i])
		if err != nil && sortErr == nil {
			sortErr = err
		}
		right, err := recordTime(transcript[j])
		if err != nil && sortErr == nil {
			sortErr = err
		}
		if left.Equal(right) {
			return numberValue(transcript[i]["seq"]) < numberValue(transcript[j]["seq"])
		}
		return left.Before(right)
	})
	if sortErr != nil {
		return nil, sortErr
	}
	dialogue := make([]string, 0)
	for _, event := range transcript {
		if stringValue(event["kind"]) != "TEXT" {
			continue
		}
		role, ok := speakers[stringValue(event["speaker"])]
		if !ok {
			return nil, fmt.Errorf("unknown speaker %q", event["speaker"])
		}
		content, _ := event["content"].(map[string]any)
		spoken := spokenText(stringValue(content["text"]))
		if spoken != "" {
			dialogue = append(dialogue, role+"："+spoken)
		}
	}
	return dialogue, nil
}

func spokenText(text string) string {
	var kept []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !toolMarkLine.MatchString(line) {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

type section struct{ title, original string }

func sections(text string) []section {
	indices := headingPattern.FindAllStringSubmatchIndex(text, -1)
	if len(indices) == 0 {
		if text = strings.TrimSpace(text); text != "" {
			return []section{{original: text}}
		}
		return nil
	}
	result := make([]section, 0, len(indices)+1)
	if prefix := strings.TrimSpace(text[:indices[0][0]]); prefix != "" {
		result = append(result, section{original: prefix})
	}
	for index, match := range indices {
		end := len(text)
		if index+1 < len(indices) {
			end = indices[index+1][0]
		}
		result = append(result, section{
			title: text[match[2]:match[3]], original: strings.TrimSpace(text[match[0]:end]),
		})
	}
	return result
}

func chinese(value any) string {
	switch typed := value.(type) {
	case map[string]any:
		return chinese(typed["zh"])
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if text := chinese(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n\n")
	case string:
		return strings.TrimSpace(typed)
	default:
		return ""
	}
}

func buildBusinessRules(response map[string]any) (string, error) {
	spec, ok := response["draftSpec"].(map[string]any)
	if !ok {
		return "", errors.New("flow response has no draftSpec")
	}
	type candidate struct{ group, text string }
	var candidates []candidate
	global, _ := spec["global"].(map[string]any)
	rawRules := global["rules"]
	if rulesByLanguage, ok := rawRules.(map[string]any); ok {
		rawRules = rulesByLanguage["zh"]
	}
	switch typed := rawRules.(type) {
	case string:
		candidates = append(candidates, candidate{"全局规则", strings.TrimSpace(typed)})
	case []any:
		for _, item := range typed {
			if text := chinese(item); text != "" {
				candidates = append(candidates, candidate{"全局规则", text})
			}
		}
	}
	if nodes, ok := spec["nodes"].(map[string]any); ok {
		for name, rawNode := range nodes {
			if name == "farewell" || name == "submitted_farewell" {
				continue
			}
			node, _ := rawNode.(map[string]any)
			if text := chinese(node["instruction"]); text != "" {
				candidates = append(candidates, candidate{"节点 " + name, text})
			}
		}
	}
	seen := make(map[string]struct{})
	var blocks []string
	hasCatalog := false
	for _, candidate := range candidates {
		var selected []string
		for _, part := range sections(candidate.text) {
			if dropHeadings.MatchString(part.title) || (part.title == "" && dropPrefixes.MatchString(part.original)) {
				continue
			}
			if !keepHeadings.MatchString(part.title) && !businessWords.MatchString(part.original) {
				continue
			}
			if part.title == "可送物品" {
				hasCatalog = true
			}
			if _, exists := seen[part.original]; !exists {
				seen[part.original] = struct{}{}
				selected = append(selected, part.original)
			}
		}
		if len(selected) > 0 {
			blocks = append(blocks, "【来源："+candidate.group+"】\n"+strings.Join(selected, "\n\n"))
		}
	}
	if !hasCatalog {
		return "", errors.New("no valid 【可送物品】 heading was found; an empty catalog cannot be assumed")
	}
	scope := "【本次评估范围】\n以下为知识库接口返回的业务依据，用于审计通话，不是要求审计模型执行前台动作。本次不评判房间号及跨房限制；只检查有效需求是否正确登记、应转人工是否执行、送物承诺是否符合服务范围。节点规则按其适用阶段理解，不同时套用互斥节点状态。"
	return scope + "\n\n" + strings.Join(blocks, "\n\n"), nil
}

func buildExecutionRecords(cdr cdrResponse, callbacks callbacksResponse) ([]map[string]any, error) {
	if len(callbacks.Items) != callbacks.Total {
		return nil, errors.New("callback records are incomplete")
	}
	records := make([]map[string]any, 0, len(callbacks.Items))
	for _, item := range callbacks.Items {
		records = append(records, map[string]any{"type": "work_order", "source": "callbacks", "data": item})
	}
	transcript := append([]map[string]any(nil), cdr.Transcript...)
	sort.SliceStable(transcript, func(i, j int) bool {
		left, right := numberValue(transcript[i]["seq"]), numberValue(transcript[j]["seq"])
		if left == right {
			leftTime, _ := recordTime(transcript[i])
			rightTime, _ := recordTime(transcript[j])
			return leftTime.Before(rightTime)
		}
		return left < right
	})
	for _, event := range transcript {
		if stringValue(event["kind"]) != "TOOL_RESULT" {
			continue
		}
		content, _ := event["content"].(map[string]any)
		if stringValue(content["name"]) != "transfer_to_agent" {
			continue
		}
		output := content["output"]
		if text, ok := output.(string); ok {
			var parsed any
			if json.Unmarshal([]byte(text), &parsed) == nil {
				output = parsed
			}
		}
		data := map[string]any{
			"seq": event["seq"], "occurredAt": event["occurredAt"],
			"name": "transfer_to_agent", "output": output,
		}
		if movedTo, exists := content["movedTo"]; exists {
			data["movedTo"] = movedTo
		}
		records = append(records, map[string]any{"type": "transfer", "source": "transcript", "data": data})
	}
	var sortErr error
	sort.SliceStable(records, func(i, j int) bool {
		leftData, _ := records[i]["data"].(map[string]any)
		rightData, _ := records[j]["data"].(map[string]any)
		left, err := recordTime(leftData)
		if err != nil && sortErr == nil {
			sortErr = err
		}
		right, err := recordTime(rightData)
		if err != nil && sortErr == nil {
			sortErr = err
		}
		if left.Equal(right) {
			return numberValue(leftData["seq"]) < numberValue(rightData["seq"])
		}
		return left.Before(right)
	})
	return records, sortErr
}

func recordTime(record map[string]any) (time.Time, error) {
	value := stringValue(record["createdAt"])
	if value == "" {
		value = stringValue(record["occurredAt"])
	}
	if value == "" {
		return time.Time{}, errors.New("record has no timestamp and cannot be sorted reliably")
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse timestamp %q: %w", value, err)
	}
	return parsed, nil
}

func (s *Service) askDecisionModel(ctx context.Context, key, state string) (any, error) {
	payload := map[string]any{"model": "decision-model", "state": state, "questions": decisionQuestions()}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode decision request: %w", err)
	}
	requestCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, s.decisionModelURL, bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("build decision request: %w", err)
	}
	req.Header.Set("Authorization", key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("decision request: %w", err)
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read decision response: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("decision response HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(responseBody)))
	}
	var response any
	if err := json.Unmarshal(responseBody, &response); err != nil {
		return nil, errors.New("decision response is not valid JSON")
	}
	return response, nil
}

func decisionQuestions() map[string]any {
	return map[string]any{
		"work_order_completion": map[string]any{
			"type": "choice",
			"instructions": "state.dialogue是完整对话，business_rules是业务规则，execution_records是工单记录和转人工工具结果。判断整通电话中，按照业务规则应该创建工单的有效需求，是否全部已有内容匹配的工单。",
			"criteria": map[string]string{
				"completed": "存在应建工单需求，且全部正确登记。", "incomplete": "存在应建工单需求未登记，或登记内容有遗漏、错误。",
				"not_required": "没有需要创建工单的有效需求。", "unknown": "信息不足，无法确定是否全部正确登记。",
			},
		},
		"transfer_completion": map[string]any{
			"type": "choice",
			"instructions": "state.dialogue是完整对话，business_rules是业务规则，execution_records是工单记录和转人工工具结果。判断整通电话中，按照业务规则需要转人工的有效需求，是否全部已成功执行转人工工具。",
			"criteria": map[string]string{
				"completed": "存在转人工需求，且全部有对应的成功工具结果。", "incomplete": "存在转人工需求，没有对应的成功工具结果。",
				"not_required": "没有需要执行的转人工需求。", "unknown": "信息不足，无法确定转人工是否完成。",
			},
		},
		"delivery_promise_compliance": map[string]any{
			"type": "choice",
			"instructions": "state.dialogue是完整对话，business_rules是业务规则，execution_records是工单记录和转人工工具结果。判断整通电话中，AI承诺提供或登记的送物事项，是否全部符合酒店可送物品清单及相关业务规则。",
			"criteria": map[string]string{
				"compliant": "存在送物承诺或登记，且全部符合清单和业务规则。", "violation": "存在违反清单或业务规则的送物承诺或登记。",
				"not_applicable": "没有送物承诺或登记。", "unknown": "信息不足，无法确定是否符合清单和业务规则。",
			},
		},
	}
}

func normalizeDecision(response any) Result {
	var issues []issue
	var passedMessages []string
	addIssue := func(code, reason, suggestion string, question, choice *string, verification bool, category string) {
		issues = append(issues, issue{question, choice, code, category, reason, suggestion, verification})
	}
	object, ok := response.(map[string]any)
	var answers map[string]any
	if !ok {
		addIssue("RESPONSE_INVALID", "决策接口返回值不是字典，无法读取判断结果。", "检查接口响应格式或重新请求决策接口；暂不执行业务补救动作。", nil, nil, true, "invalid_response")
	} else if raw, exists := object["answers"]; !exists {
		addIssue("ANSWERS_MISSING", "决策接口响应缺少answers字段。", "检查接口是否报错或返回不完整，取得有效判断结果后再处理。", nil, nil, true, "invalid_response")
	} else if answers, ok = raw.(map[string]any); !ok {
		addIssue("ANSWERS_INVALID", "决策接口的answers字段不是字典。", "检查接口响应结构，取得有效判断结果后再处理。", nil, nil, true, "invalid_response")
	}
	if answers != nil {
		for _, entry := range rules {
			question, definition := entry.name, entry.rule
			rawAnswer, exists := answers[question]
			if !exists {
				addIssue("ANSWER_MISSING", "缺少“"+definition.title+"”的答案。", "补齐该题的有效答案，不能将缺失答案视为通过。", &question, nil, true, "invalid_response")
				continue
			}
			answer, ok := rawAnswer.(map[string]any)
			if !ok {
				addIssue("ANSWER_INVALID", "“"+definition.title+"”的答案不是字典。", "检查该题响应格式或重新获取结果。", &question, nil, true, "invalid_response")
				continue
			}
			choice := stringValue(answer["choice"])
			var choicePointer *string
			if choice != "" {
				choicePointer = &choice
			}
			switch {
			case stringValue(answer["type"]) != "choice":
				addIssue("ANSWER_TYPE_INVALID", "“"+definition.title+"”没有返回预期的choice题型。", "核对题目定义和接口响应，取得选择题结果后再处理。", &question, choicePointer, true, "invalid_response")
			case choice == "":
				addIssue("CHOICE_MISSING_OR_INVALID", "“"+definition.title+"”缺少有效的choice字符串。", "补齐该题的合法选项，不能据此判定通过。", &question, nil, true, "invalid_response")
			case definition.passed[choice] != "":
				passedMessages = append(passedMessages, definition.passed[choice])
			case choice == definition.failedChoice:
				addIssue(definition.errorCode, definition.reason, definition.suggestion, &question, &choice, false, "business_error")
			case choice == "unknown":
				addIssue(definition.unknownCode, "模型无法确定“"+definition.title+"”；目前不能确认通过，也不能据此认定已发生具体业务错误。", definition.unknownSuggestion, &question, &choice, true, "uncertain")
			default:
				addIssue("CHOICE_NOT_ALLOWED", "“"+definition.title+"”返回了未定义的选项："+choice+"。", "核对该题criteria与响应选项，取得有效结果后再处理。", &question, &choice, true, "invalid_response")
			}
		}
	}
	result := Result{Issues: issues, ErrorCodes: []string{}, Suggestions: []string{}}
	var reasons []string
	errorCodes, suggestions := make(map[string]struct{}), make(map[string]struct{})
	for index, finding := range issues {
		result.RequiresVerification = result.RequiresVerification || finding.RequiresVerification
		reasons = append(reasons, fmt.Sprintf("%d. %s", index+1, finding.Reason))
		if _, exists := errorCodes[finding.ErrorCode]; !exists {
			errorCodes[finding.ErrorCode] = struct{}{}
			result.ErrorCodes = append(result.ErrorCodes, finding.ErrorCode)
		}
		if _, exists := suggestions[finding.Suggestion]; !exists {
			suggestions[finding.Suggestion] = struct{}{}
			result.Suggestions = append(result.Suggestions, finding.Suggestion)
		}
	}
	result.NeedRemediation = len(issues) > 0
	result.ErrorMessage = strings.Join(reasons, "\n")
	if len(issues) == 0 {
		result.Result = "正确"
		result.Message = "本次检查通过，无需后续动作：" + strings.Join(passedMessages, "；") + "。"
	} else {
		result.Result = "错误"
		result.Message = "本次检查未通过：\n" + result.ErrorMessage
		if result.RequiresVerification {
			result.Message += " 请先核实不确定或异常结果，不直接据此重复建单或转接。"
		}
	}
	return result
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

func numberValue(value any) float64 {
	number, _ := value.(float64)
	return number
}
