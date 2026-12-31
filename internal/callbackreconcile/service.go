// SPDX-License-Identifier: Apache-2.0

// Package callbackreconcile repairs callback promises a finished AI call did
// not persist. The database row is the durable queue; the model only decides
// what is missing, while this package owns validation, concurrency and writes.
package callbackreconcile

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/catalog"
	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
	"github.com/rasonyang/ai-native-callcenter/internal/phonenum"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
	"github.com/rasonyang/ai-native-callcenter/internal/textllm"
)

const (
	PromptVersion  = "CALLBACK_RECONCILE_V8"
	textModelName  = "deepseek-v4.1-flash"
	defaultTimeout = 30 * time.Second
	// V2 sends only the deliverable list from the flow. Keep a conservative
	// ceiling for long calls; the renderer drops the oldest transcript lines
	// while preserving later corrections and cancellations.
	defaultBudgetChars  = 24000
	defaultPollInterval = 5 * time.Second
	defaultSettle       = 2 * time.Second
	defaultMaxAttempts  = 3
	maxCallbacksPerCall = 10
	maxMessageRunes     = 1000
	maxErrorRunes       = 1000
)

// ModelName is the text model used by reconciliation and startup diagnostics.
func ModelName() string { return textModelName }

// textModelBase resolves the Chat Completions base from the selected model
// account. The account endpoint is the realtime URL used by the voice path;
// textllm.ChatBase turns its host into the compatible-mode HTTP API. An empty
// endpoint follows the model account's usual "use the deployment default".
func textModelBase(account modelconfig.Account) (string, error) {
	endpoint := strings.TrimSpace(account.Endpoint)
	if endpoint == "" {
		endpoint = provider.QwenProfile().Endpoint
	}
	base, err := textllm.ChatBase(endpoint)
	if err != nil {
		return "", fmt.Errorf("resolve text model endpoint for model account %s: %w", account.ID, err)
	}
	return base, nil
}

func textModelClient(account modelconfig.Account) (*textllm.HTTP, error) {
	base, err := textModelBase(account)
	if err != nil {
		return nil, err
	}
	return textllm.New(textllm.Config{Endpoint: base, Model: textModelName, APIKey: account.APIKey}, nil)
}

// Ledger is the finished-call data the reconciler reads.
type Ledger interface {
	GetCDR(context.Context, uuid.UUID) (store.CDR, error)
	ListTranscript(context.Context, uuid.UUID) ([]store.TranscriptLine, error)
	ListCallbacks(context.Context, string, *uuid.UUID, int, int) ([]store.Callback, int64, error)
	EnqueueCallbackReconcile(context.Context, uuid.UUID) error
	ClaimCallbackReconcile(context.Context, string, time.Time, int) (store.CallbackReconcileClaim, bool, error)
	FailExhaustedCallbackReconciles(context.Context, int) (int64, error)
	PinCallbackReconcileFlow(context.Context, store.CallbackReconcileClaim, uuid.UUID, string, string) error
	SkipCallbackReconcile(context.Context, store.CallbackReconcileClaim, string, string) error
	CompleteCallbackReconcile(context.Context, store.CallbackReconcileClaim, store.CallbackReconcileResult) ([]store.Callback, error)
	FailCallbackReconcile(context.Context, store.CallbackReconcileClaim, string, time.Time, string) error
	RecordCallbackReconcileAttempt(context.Context, store.CallbackReconcileAttempt) error
}

// Flows supplies the immutable published flow revision used as model policy.
type Flows interface {
	Summary(context.Context, uuid.UUID) (store.FlowSummary, error)
	Revision(context.Context, uuid.UUID, uuid.UUID) (store.FlowRevision, error)
}

// Numbers supplies the DID's fallback queue for a repaired callback.
type Numbers interface {
	DIDs(context.Context) ([]catalog.DID, error)
}

type Accounts interface {
	FirstEnabledAccount(context.Context, string) (modelconfig.Account, error)
}

// Publisher announces a committed callback to live clients.
type Publisher func(store.Callback)

// Service owns the durable work queue and its workers.
type Service struct {
	ledger    Ledger
	flows     Flows
	numbers   Numbers
	accounts  Accounts
	publish   Publisher
	log       *slog.Logger
	workerID  string
	leaseFor  time.Duration
	country   string
	dialForm  phonenum.DialForm
	slots     chan struct{}
	wake      chan struct{}
	waitGroup sync.WaitGroup
	onDone    func(uuid.UUID)
}

// New constructs a reconciler. It does not start workers or touch the database.
func New(ledger Ledger, flows Flows, numbers Numbers, accounts Accounts, publish Publisher,
	defaultCountryCode string, dialForm phonenum.DialForm, log *slog.Logger, onDone func(uuid.UUID)) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		ledger: ledger, flows: flows, numbers: numbers, accounts: accounts, publish: publish,
		log: log, workerID: newWorkerID(), country: defaultCountryCode, dialForm: dialForm,
		leaseFor: defaultTimeout + defaultSettle + 30*time.Second,
		slots:    make(chan struct{}, 2), wake: make(chan struct{}, 1),
		onDone: onDone,
	}
}

func newWorkerID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Enqueue records one finished call for reconciliation. Repeated finish paths
// are harmless: call_id is the task's primary key.
func (s *Service) Enqueue(ctx context.Context, callID uuid.UUID) error {
	err := s.ledger.EnqueueCallbackReconcile(ctx, callID)
	if err == nil {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return err
}

// Run drains due jobs until ctx ends. Every instance may run it: row locks,
// leases and claim tokens make the queue safe for competing workers.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(defaultPollInterval)
	defer ticker.Stop()
	for {
		s.drain(ctx)
		select {
		case <-ctx.Done():
			s.waitGroup.Wait()
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

func (s *Service) drain(ctx context.Context) {
	if n, err := s.ledger.FailExhaustedCallbackReconciles(ctx, defaultMaxAttempts); err != nil {
		s.log.ErrorContext(ctx, "cannot fail exhausted callback reconciliations", "error", err)
		return
	} else if n > 0 {
		s.log.WarnContext(ctx, "failed callback reconciliations whose final worker disappeared", "jobs", n)
	}
	for len(s.slots) < cap(s.slots) {
		j, ok, err := s.claim(ctx)
		if err != nil {
			s.log.ErrorContext(ctx, "cannot claim callback reconciliation", "error", err)
			return
		}
		if !ok {
			return
		}
		s.slots <- struct{}{}
		s.waitGroup.Add(1)
		go func() {
			defer s.waitGroup.Done()
			defer func() { <-s.slots }()
			s.runJob(j)
		}()
	}
}

func (s *Service) claim(ctx context.Context) (store.CallbackReconcileClaim, bool, error) {
	return s.ledger.ClaimCallbackReconcile(ctx, s.workerID, time.Now().Add(s.leaseFor), defaultMaxAttempts)
}

func (s *Service) runJob(j store.CallbackReconcileClaim) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout+defaultSettle)
	defer cancel()
	log := s.log.With("callId", j.CallID, "attempt", j.Attempts, "workerId", s.workerID)

	if defaultSettle > 0 {
		select {
		case <-time.After(defaultSettle):
		case <-ctx.Done():
			s.fail(j, ctx.Err())
			return
		}
	}
	if err := s.reconcileAndNotify(ctx, j); err != nil {
		if errors.Is(err, store.ErrCallbackReconcileClaimLost) {
			log.Info("callback reconciliation claim was superseded")
			return
		}
		log.Error("callback reconciliation failed", "error", err)
		s.fail(j, err)
	}
}

func (s *Service) reconcileAndNotify(ctx context.Context, j store.CallbackReconcileClaim) error {
	if err := s.reconcile(ctx, j); err != nil {
		return err
	}
	// Both completion paths have already committed DONE under the claim token.
	if s.onDone != nil {
		s.onDone(j.CallID)
	}
	return nil
}

type modelAnswer struct {
	ExpectedCount    int               `json:"expectedCount"`
	MissingCallbacks []missingCallback `json:"missingCallbacks"`
}

type missingCallback struct {
	Message        string `json:"message"`
	EvidenceSeqs   []int  `json:"evidenceSeqs"`
	PolicyEvidence string `json:"policyEvidence"`
}

type reconcileTrace struct {
	startedAt    time.Time
	modelInput   []byte
	rawOutput    string
	hasRawOutput bool
	skipped      bool
}

func (s *Service) reconcile(ctx context.Context, j store.CallbackReconcileClaim) (retErr error) {
	trace := &reconcileTrace{startedAt: time.Now()}
	defer func() {
		s.recordAttempt(j, trace, retErr)
	}()

	cdr, err := s.ledger.GetCDR(ctx, j.CallID)
	if err != nil {
		return fmt.Errorf("read CDR: %w", err)
	}
	lines, err := s.ledger.ListTranscript(ctx, j.CallID)
	if err != nil {
		return fmt.Errorf("read transcript: %w", err)
	}
	if !needsReconcile(cdr, lines) {
		if err := s.completeSkipped(ctx, j); err != nil {
			return err
		}
		trace.skipped = true
		return nil
	}

	revisionID, rawSpec, err := s.flowRevision(ctx, j, *cdr.FlowID)
	if err != nil {
		return err
	}
	callbacks, total, err := s.ledger.ListCallbacks(ctx, "", &j.CallID, 200, 0)
	if err != nil {
		return fmt.Errorf("read callbacks: %w", err)
	}
	if total > 200 {
		return fmt.Errorf("call has %d callbacks, above reconciliation limit 200", total)
	}

	prompt, err := buildPrompt(cdr, rawSpec, lines, callbacks, defaultBudgetChars)
	if err != nil {
		return err
	}
	account, err := s.accounts.FirstEnabledAccount(ctx, provider.NameQwen)
	if err != nil {
		return fmt.Errorf("read first enabled qwen model account: %w", err)
	}
	llm, err := textModelClient(account)
	if err != nil {
		return fmt.Errorf("build text model: %w", err)
	}
	modelRequest := textllm.Request{System: systemPrompt, User: prompt, JSON: true, DisableThinking: true}
	modelInput, err := llm.RequestJSON(modelRequest)
	if err != nil {
		return fmt.Errorf("encode model input: %w", err)
	}
	trace.modelInput = modelInput
	rawAnswer, err := llm.Complete(ctx, modelRequest)
	if err != nil {
		return fmt.Errorf("text model: %w", err)
	}
	trace.rawOutput, trace.hasRawOutput = rawAnswer, true
	answer, err := parseAnswer(rawAnswer, lines)
	if err != nil {
		return err
	}
	answer, refused := filterRefusedCallbacks(answer, lines, trustedCallerNumber(cdr))
	if refused > 0 {
		s.log.WarnContext(ctx, "removed explicitly refused callback requests",
			"callId", j.CallID, "removedCount", refused)
	}
	answer = applyRequiredRoomPrefix(answer, rawSpec, trustedCallerNumber(cdr))
	if err := validateMessageFacts(answer, lines, rawSpec, trustedCallerNumber(cdr)); err != nil {
		return err
	}
	correctExpected := int(total) + len(answer.MissingCallbacks)
	if answer.ExpectedCount != correctExpected {
		s.log.WarnContext(ctx, "corrected callback reconciliation expected count",
			"callId", j.CallID, "modelExpectedCount", answer.ExpectedCount, "correctExpectedCount", correctExpected)
		answer.ExpectedCount = correctExpected
	}
	modelOutput, _ := json.Marshal(answer)

	phone, ok := callbackNumber(cdr, s.country, s.dialForm)
	if !ok && len(answer.MissingCallbacks) > 0 {
		return errors.New("the call has no usable callback number")
	}
	queueID, err := s.fallbackQueue(ctx, cdr.DID)
	if err != nil {
		return fmt.Errorf("read DID fallback queue: %w", err)
	}
	created, err := s.commit(ctx, j, revisionID, answer, modelInput, modelOutput, int(total), phone, queueID)
	if err != nil {
		return err
	}
	for _, cb := range created {
		if s.publish != nil {
			s.publish(cb)
		}
	}
	s.log.InfoContext(ctx, "callback reconciliation completed", "callId", j.CallID,
		"expectedCount", answer.ExpectedCount, "existingCount", total, "createdCount", len(created),
		"model", textModelName, "modelAccountId", account.ID)
	return nil
}

func hasCustomerText(lines []store.TranscriptLine) bool {
	return slices.ContainsFunc(lines, func(line store.TranscriptLine) bool {
		return line.Speaker == store.SpeakerCustomer && line.Kind == store.TranscriptKindText &&
			strings.TrimSpace(textOf(line)) != ""
	})
}

// needsReconcile reports whether a finished call carries an AI conversation
// that the reconciler should inspect. The final CDR status alone cannot decide
// that: a caller who spoke to the bot and then abandoned a queue, or an
// unanswered agent leg, ends NO_ANSWER even though the bot may have promised a
// callback. BotSec > 0 keeps that conversation in scope; calls without a flow
// or without customer text still have nothing to reconcile.
func needsReconcile(cdr store.CDR, lines []store.TranscriptLine) bool {
	if cdr.FlowID == nil || !hasCustomerText(lines) {
		return false
	}
	return cdr.Status == store.CDRStatusAnswered || cdr.BotSec > 0
}

func textOf(line store.TranscriptLine) string {
	text, _ := line.Content["text"].(string)
	return text
}

func (s *Service) flowRevision(ctx context.Context, j store.CallbackReconcileClaim, flowID uuid.UUID) (uuid.UUID, json.RawMessage, error) {
	revisionID := j.FlowRevisionID
	if revisionID == nil {
		summary, err := s.flows.Summary(ctx, flowID)
		if err != nil {
			return uuid.Nil, nil, fmt.Errorf("read flow: %w", err)
		}
		if summary.PublishedRevisionID == nil {
			return uuid.Nil, nil, errors.New("flow has no published revision")
		}
		revisionID = summary.PublishedRevisionID
	}
	if err := s.ledger.PinCallbackReconcileFlow(ctx, j, *revisionID, PromptVersion, textModelName); err != nil {
		return uuid.Nil, nil, err
	}
	revision, err := s.flows.Revision(ctx, flowID, *revisionID)
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("read flow revision: %w", err)
	}
	return *revisionID, json.RawMessage(revision.Spec), nil
}

func (s *Service) fallbackQueue(ctx context.Context, did string) (*uuid.UUID, error) {
	dids, err := s.numbers.DIDs(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range dids {
		if d.Number == did {
			return d.FallbackQueueID, nil
		}
	}
	return nil, nil
}

func callbackNumber(cdr store.CDR, country string, form phonenum.DialForm) (string, bool) {
	if cdr.CallType != "OUTBOUND" {
		// An inbound caller may be a hotel room or PBX extension rather than a
		// public telephone number. The live take_message path preserves that ANI
		// unchanged, and post-call compensation must create the same callback.
		number := strings.TrimSpace(cdr.FromNumber)
		return number, number != ""
	}
	return phonenum.Callback(cdr.ToNumber, country, form)
}

func parseAnswer(raw string, lines []store.TranscriptLine) (modelAnswer, error) {
	dec := json.NewDecoder(strings.NewReader(stripFence(raw)))
	dec.DisallowUnknownFields()
	var answer modelAnswer
	if err := dec.Decode(&answer); err != nil {
		return modelAnswer{}, fmt.Errorf("model answer is not the required JSON object: %w", err)
	}
	if answer.ExpectedCount < 0 || answer.ExpectedCount > maxCallbacksPerCall {
		return modelAnswer{}, fmt.Errorf("expectedCount %d is outside 0..%d", answer.ExpectedCount, maxCallbacksPerCall)
	}
	if len(answer.MissingCallbacks) > maxCallbacksPerCall {
		return modelAnswer{}, fmt.Errorf("model returned %d missing callbacks, maximum is %d",
			len(answer.MissingCallbacks), maxCallbacksPerCall)
	}
	customers := make(map[int]bool)
	for _, line := range lines {
		if line.Speaker == store.SpeakerCustomer && line.Kind == store.TranscriptKindText && strings.TrimSpace(textOf(line)) != "" {
			customers[line.Seq] = true
		}
	}
	seen := make(map[string]bool)
	clean := make([]missingCallback, 0, len(answer.MissingCallbacks))
	for _, item := range answer.MissingCallbacks {
		item.Message = strings.TrimSpace(item.Message)
		item.PolicyEvidence = strings.TrimSpace(item.PolicyEvidence)
		if item.Message == "" || utf8.RuneCountInString(item.Message) > maxMessageRunes {
			return modelAnswer{}, errors.New("a missing callback has an empty or overlong message")
		}
		if len(item.EvidenceSeqs) == 0 {
			return modelAnswer{}, errors.New("a missing callback has no customer evidence")
		}
		slices.Sort(item.EvidenceSeqs)
		item.EvidenceSeqs = slices.Compact(item.EvidenceSeqs)
		for _, seq := range item.EvidenceSeqs {
			if !customers[seq] {
				return modelAnswer{}, fmt.Errorf("evidence seq %d is not a customer text line", seq)
			}
		}
		key := normalizeMessage(item.Message)
		if seen[key] {
			continue
		}
		seen[key] = true
		clean = append(clean, item)
	}
	answer.MissingCallbacks = clean
	return answer, nil
}

func stripFence(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") {
		if i := strings.Index(raw, "\n"); i >= 0 {
			raw = raw[i+1:]
		}
		raw = strings.TrimSuffix(strings.TrimSpace(raw), "```")
	}
	return strings.TrimSpace(raw)
}

func normalizeMessage(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

func applyRequiredRoomPrefix(answer modelAnswer, flowPolicy json.RawMessage, trustedCaller string) modelAnswer {
	if trustedCaller == "" {
		return answer
	}
	policy := string(flowPolicy)
	prefix := ""
	if strings.Contains(policy, "{slots.caller}房") {
		prefix = trustedCaller + "房"
	} else if strings.Contains(strings.ToLower(policy), "{slots.caller} room") {
		prefix = trustedCaller + " room "
	}
	if prefix == "" {
		return answer
	}
	for i := range answer.MissingCallbacks {
		if !strings.HasPrefix(strings.ToLower(answer.MissingCallbacks[i].Message), strings.ToLower(prefix)) {
			answer.MissingCallbacks[i].Message = prefix + strings.TrimSpace(answer.MissingCallbacks[i].Message)
		}
	}
	return answer
}

var asciiNumber = regexp.MustCompile(`[0-9]+`)

var refusalMarkers = []string{
	"没有", "不提供", "无法提供", "不能提供", "不支持", "不能送", "无法送", "不可以送",
	"not available", "unavailable", "do not provide", "don't provide", "cannot provide", "can't provide",
}

var genericTerms = map[string]bool{
	"可以": true, "提供": true, "服务": true, "配送": true, "我们": true, "这边": true,
	"给我": true, "帮我": true, "过来": true, "客人": true, "需要": true, "安排": true,
}

func validateMessageFacts(answer modelAnswer, lines []store.TranscriptLine, flowPolicy json.RawMessage,
	trustedCaller string) error {
	allowedNumbers := map[string]bool{}
	if trustedCaller != "" {
		allowedNumbers[trustedCaller] = true
	}
	textBySeq := make(map[int]string, len(lines))
	for _, line := range lines {
		if line.Speaker != store.SpeakerCustomer || line.Kind != store.TranscriptKindText {
			continue
		}
		text := textOf(line)
		textBySeq[line.Seq] = text
		for _, number := range asciiNumber.FindAllString(text, -1) {
			allowedNumbers[number] = true
		}
	}
	requiresFixedRoom := strings.Contains(string(flowPolicy), "{slots.caller}房") ||
		strings.Contains(string(flowPolicy), "{slots.caller} room")
	deliverables := deliverableItems(flowPolicy)
	for _, item := range answer.MissingCallbacks {
		if requiresFixedRoom && trustedCaller != "" &&
			!strings.HasPrefix(item.Message, trustedCaller+"房") &&
			!strings.HasPrefix(strings.ToLower(item.Message), strings.ToLower(trustedCaller+" room")) {
			return fmt.Errorf("callback message does not start with the trusted caller room %q", trustedCaller)
		}
		for _, number := range asciiNumber.FindAllString(item.Message, -1) {
			if !allowedNumbers[number] {
				return fmt.Errorf("callback message contains unsupported number %q", number)
			}
		}
		for _, seq := range item.EvidenceSeqs {
			if strings.TrimSpace(textBySeq[seq]) == "" {
				return fmt.Errorf("callback evidence seq %d has no customer text", seq)
			}
		}
		if item.PolicyEvidence != "" && !deliverables[normalizePolicyItem(item.PolicyEvidence)] {
			return fmt.Errorf("callback policy evidence is not present in the published flow: %q", item.PolicyEvidence)
		}
	}
	return nil
}

var deliverableSections = []*regexp.Regexp{
	regexp.MustCompile(`(?m)【可送物品】\s*\n([^\n]+)`),
	regexp.MustCompile(`(?mi)Deliverable items\s*\n([^\n]+)`),
}

func deliverableItems(flowPolicy json.RawMessage) map[string]bool {
	items := map[string]bool{}
	list, err := deliverableItemList(flowPolicy)
	if err != nil {
		return items
	}
	for _, item := range list {
		items[normalizePolicyItem(item)] = true
	}
	return items
}

func deliverableItemList(flowPolicy json.RawMessage) ([]string, error) {
	list := []string{}
	seen := map[string]bool{}
	var policy any
	if err := json.Unmarshal(flowPolicy, &policy); err != nil {
		return nil, fmt.Errorf("decode published flow policy: %w", err)
	}
	walkPolicyStrings(policy, func(text string) {
		for _, section := range deliverableSections {
			for _, match := range section.FindAllStringSubmatch(text, -1) {
				if len(match) < 2 {
					continue
				}
				for _, item := range strings.FieldsFunc(match[1], func(r rune) bool {
					return r == ',' || r == '，' || r == '、'
				}) {
					item = strings.TrimSpace(item)
					if normalized := normalizePolicyItem(item); normalized != "" && !seen[normalized] {
						seen[normalized] = true
						list = append(list, item)
					}
				}
			}
		}
	})
	return list, nil
}

func walkPolicyStrings(value any, visit func(string)) {
	switch typed := value.(type) {
	case string:
		visit(typed)
	case []any:
		for _, child := range typed {
			walkPolicyStrings(child, visit)
		}
	case map[string]any:
		for _, child := range typed {
			walkPolicyStrings(child, visit)
		}
	}
}

func normalizePolicyItem(item string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(item)), " "))
}

func filterRefusedCallbacks(answer modelAnswer, lines []store.TranscriptLine, trustedCaller string) (modelAnswer, int) {
	textBySeq := make(map[int]string, len(lines))
	for _, line := range lines {
		if line.Speaker == store.SpeakerCustomer && line.Kind == store.TranscriptKindText {
			textBySeq[line.Seq] = textOf(line)
		}
	}
	kept := make([]missingCallback, 0, len(answer.MissingCallbacks))
	for _, item := range answer.MissingCallbacks {
		if _, refused := matchingBotRefusal(item, lines, textBySeq, trustedCaller); refused {
			continue
		}
		kept = append(kept, item)
	}
	removed := len(answer.MissingCallbacks) - len(kept)
	answer.MissingCallbacks = kept
	return answer, removed
}

func matchingBotRefusal(item missingCallback, lines []store.TranscriptLine, customerText map[int]string,
	trustedCaller string) (string, bool) {
	request := strings.TrimPrefix(item.Message, trustedCaller+"房")
	request += " "
	for _, seq := range item.EvidenceSeqs {
		request += customerText[seq] + " "
	}
	requestTerms := significantTerms(request)
	for _, line := range lines {
		if line.Speaker != store.SpeakerBot || line.Kind != store.TranscriptKindText {
			continue
		}
		text := strings.TrimSpace(textOf(line))
		if !isExplicitRefusal(text) {
			continue
		}
		for term := range significantTerms(text) {
			if requestTerms[term] {
				return text, true
			}
		}
	}
	return "", false
}

func isExplicitRefusal(text string) bool {
	lower := strings.ToLower(text)
	return slices.ContainsFunc(refusalMarkers, func(marker string) bool {
		return strings.Contains(lower, marker)
	})
}

func significantTerms(text string) map[string]bool {
	terms := map[string]bool{}
	runes := []rune(strings.ToLower(text))
	for i := 0; i+1 < len(runes); i++ {
		if !isHan(runes[i]) || !isHan(runes[i+1]) {
			continue
		}
		term := string(runes[i : i+2])
		if !genericTerms[term] {
			terms[term] = true
		}
	}
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z')
	}) {
		if len(word) >= 4 && word != "provide" && word != "service" {
			terms[word] = true
		}
	}
	return terms
}

func isHan(r rune) bool {
	return r >= '\u4e00' && r <= '\u9fff'
}

func (s *Service) commit(ctx context.Context, j store.CallbackReconcileClaim, revisionID uuid.UUID, answer modelAnswer,
	modelInput, modelOutput []byte, existingCount int, phone string, queueID *uuid.UUID) ([]store.Callback, error) {
	messages := make([]string, 0, len(answer.MissingCallbacks))
	for _, missing := range answer.MissingCallbacks {
		messages = append(messages, missing.Message)
	}
	return s.ledger.CompleteCallbackReconcile(ctx, j, store.CallbackReconcileResult{
		FlowRevisionID: revisionID, PromptVersion: PromptVersion, Model: textModelName,
		ExpectedCount: answer.ExpectedCount, ExistingCount: existingCount,
		ModelInput: modelInput, ModelOutput: modelOutput,
		PhoneNumber: phone, QueueID: queueID, MissingMessages: messages,
	})
}

func (s *Service) completeSkipped(ctx context.Context, j store.CallbackReconcileClaim) error {
	return s.ledger.SkipCallbackReconcile(ctx, j, PromptVersion, textModelName)
}

func (s *Service) fail(j store.CallbackReconcileClaim, cause error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	message := truncateRunes(cause.Error(), maxErrorRunes)
	status := "RETRY"
	next := 10 * time.Second
	if j.Attempts >= defaultMaxAttempts {
		status = "FAILED"
		next = 0
	} else if j.Attempts > 1 {
		next = time.Minute
	}
	err := s.ledger.FailCallbackReconcile(ctx, j, status, time.Now().Add(next), message)
	if err != nil {
		s.log.Error("could not settle callback reconciliation failure", "callId", j.CallID, "error", err)
		return
	}
}

func (s *Service) recordAttempt(j store.CallbackReconcileClaim, trace *reconcileTrace, reconcileErr error) {
	if j.Attempts <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	status := "DONE"
	errorText := ""
	if reconcileErr != nil {
		status = "FAILED"
		errorText = truncateRunes(reconcileErr.Error(), maxErrorRunes)
	} else if trace.skipped {
		status = "SKIPPED"
	}
	var rawOutput *string
	if trace.hasRawOutput {
		rawOutput = &trace.rawOutput
	}
	if err := s.ledger.RecordCallbackReconcileAttempt(ctx, store.CallbackReconcileAttempt{
		CallID: j.CallID, Attempt: j.Attempts, Status: status, WorkerID: s.workerID,
		StartedAt: trace.startedAt, CompletedAt: time.Now(),
		ModelInput: trace.modelInput, RawOutput: rawOutput, Error: errorText,
	}); err != nil {
		s.log.WarnContext(ctx, "could not record callback reconciliation attempt",
			"callId", j.CallID, "attempt", j.Attempts, "error", err)
	}
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
