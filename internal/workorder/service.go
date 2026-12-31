// SPDX-License-Identifier: Apache-2.0

// Package workorder reconstructs a finished call's callbacks into independent
// work orders.  The call's transcript is used to decide which callback needs
// remain, were corrected, or were cancelled; callbacks remain the scope of
// things that may become work orders.
package workorder

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
	"github.com/rasonyang/ai-native-callcenter/internal/textllm"
)

const (
	textModelName     = "deepseek-v4.1-flash"
	defaultPoll       = 5 * time.Second
	defaultTimeout    = 2 * time.Minute
	defaultAttempts   = 3
	transcriptOverlap = 8
)

// ModelName is the text model used by reconstruction.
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

func textModelClient(account modelconfig.Account) (textllm.Client, error) {
	base, err := textModelBase(account)
	if err != nil {
		return nil, err
	}
	return textllm.New(textllm.Config{Endpoint: base, Model: textModelName, APIKey: account.APIKey}, nil)
}

type Ledger interface {
	EnqueueWorkOrderGeneration(context.Context, uuid.UUID) error
	EnqueueMissingWorkOrderGenerations(context.Context) (int64, error)
	ListTranscript(context.Context, uuid.UUID) ([]store.TranscriptLine, error)
	ListCallbacks(context.Context, string, *uuid.UUID, int, int) ([]store.Callback, int64, error)
	ClaimWorkOrderGeneration(context.Context, string, time.Time, int) (store.WorkOrderGenerationClaim, bool, error)
	FailExhaustedWorkOrderGenerations(context.Context, int) (int64, error)
	FailWorkOrderGeneration(context.Context, store.WorkOrderGenerationClaim, string, time.Time, string) error
	CompleteWorkOrderGeneration(context.Context, store.WorkOrderGenerationClaim, []store.WorkOrderDraft, string, string) (int, error)
}

type Accounts interface {
	FirstEnabledAccount(context.Context, string) (modelconfig.Account, error)
}

type Service struct {
	ledger      Ledger
	accounts    Accounts
	log         *slog.Logger
	workerID    string
	slots       chan struct{}
	wake        chan struct{}
	wg          sync.WaitGroup
	budget      int
	newModel    func(modelconfig.Account) (textllm.Client, error)
	onGenerated func(uuid.UUID)
}

func New(ledger Ledger, accounts Accounts, log *slog.Logger, onGenerated func(uuid.UUID)) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		ledger: ledger, accounts: accounts, log: log, workerID: newWorkerID(), onGenerated: onGenerated,
		slots: make(chan struct{}, 2), wake: make(chan struct{}, 1), budget: defaultBudget,
		newModel: textModelClient,
	}
}

func newWorkerID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Enqueue schedules the single reconstruction job for a finished call.  It is
// safe to call repeatedly; the database has one job per call.
func (s *Service) Enqueue(ctx context.Context, callID uuid.UUID) error {
	err := s.ledger.EnqueueWorkOrderGeneration(ctx, callID)
	if err == nil {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return err
}

func (s *Service) Run(ctx context.Context) {
	if n, err := s.ledger.EnqueueMissingWorkOrderGenerations(ctx); err != nil {
		s.log.ErrorContext(ctx, "cannot enqueue historical work order generations", "error", err)
	} else if n > 0 {
		s.log.InfoContext(ctx, "queued historical work order generations", "jobs", n)
	}
	ticker := time.NewTicker(defaultPoll)
	defer ticker.Stop()
	for {
		s.drain(ctx)
		select {
		case <-ctx.Done():
			s.wg.Wait()
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

func (s *Service) drain(ctx context.Context) {
	if n, err := s.ledger.FailExhaustedWorkOrderGenerations(ctx, defaultAttempts); err != nil {
		s.log.ErrorContext(ctx, "cannot fail exhausted work order generations", "error", err)
		return
	} else if n > 0 {
		s.log.WarnContext(ctx, "failed work order generations whose final worker disappeared", "jobs", n)
	}
	for len(s.slots) < cap(s.slots) {
		claim, ok, err := s.ledger.ClaimWorkOrderGeneration(
			ctx, s.workerID, time.Now().Add(defaultTimeout+time.Minute), defaultAttempts)
		if err != nil {
			s.log.ErrorContext(ctx, "cannot claim work order generation", "error", err)
			return
		}
		if !ok {
			return
		}
		s.slots <- struct{}{}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() { <-s.slots }()
			s.runJob(claim)
		}()
	}
}

func (s *Service) runJob(claim store.WorkOrderGenerationClaim) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()
	log := s.log.With("callId", claim.CallID, "attempt", claim.Attempts, "workerId", s.workerID)
	if err := s.reconstruct(ctx, claim); err != nil {
		if errors.Is(err, store.ErrWorkOrderGenerationClaimLost) {
			log.Info("work order generation claim was superseded")
			return
		}
		log.Error("work order generation failed", "error", err)
		s.fail(claim, err)
	}
}

func (s *Service) fail(claim store.WorkOrderGenerationClaim, cause error) {
	status := "RETRY"
	next := time.Now().Add(time.Duration(claim.Attempts) * 30 * time.Second)
	if claim.Attempts >= defaultAttempts {
		status = "FAILED"
	}
	reason := cause.Error()
	if utf8.RuneCountInString(reason) > 1000 {
		reason = string([]rune(reason)[:1000])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.ledger.FailWorkOrderGeneration(ctx, claim, status, next, reason); err != nil &&
		!errors.Is(err, store.ErrWorkOrderGenerationClaimLost) {
		s.log.Error("cannot record work order generation failure", "callId", claim.CallID, "error", err)
	}
}

func (s *Service) reconstruct(ctx context.Context, claim store.WorkOrderGenerationClaim) error {
	callbacks, err := s.allCallbacks(ctx, claim.CallID)
	if err != nil {
		return fmt.Errorf("read callbacks: %w", err)
	}
	if len(callbacks) == 0 {
		_, err := s.ledger.CompleteWorkOrderGeneration(ctx, claim, nil, PromptVersion, textModelName)
		return err
	}
	lines, err := s.ledger.ListTranscript(ctx, claim.CallID)
	if err != nil {
		return fmt.Errorf("read transcript: %w", err)
	}
	account, err := s.accounts.FirstEnabledAccount(ctx, provider.NameQwen)
	if err != nil {
		return fmt.Errorf("read first enabled qwen model account: %w", err)
	}
	llm, err := s.newModel(account)
	if err != nil {
		return fmt.Errorf("build text model: %w", err)
	}

	drafts, err := s.reconstructDrafts(ctx, llm, callbacks, lines)
	if err != nil {
		return err
	}
	created, err := s.ledger.CompleteWorkOrderGeneration(ctx, claim, drafts, PromptVersion, textModelName)
	if err != nil {
		return err
	}
	s.log.InfoContext(ctx, "work orders generated", "callId", claim.CallID,
		"callbackCount", len(callbacks), "workOrderCount", created,
		"model", textModelName, "modelAccountId", account.ID)
	if created > 0 && s.onGenerated != nil {
		s.onGenerated(claim.CallID)
	}
	return nil
}

func (s *Service) allCallbacks(ctx context.Context, callID uuid.UUID) ([]store.Callback, error) {
	const pageSize = 200
	var all []store.Callback
	for offset := 0; ; {
		rows, total, err := s.ledger.ListCallbacks(ctx, "", &callID, pageSize, offset)
		if err != nil {
			return nil, err
		}
		all = append(all, rows...)
		if len(rows) == 0 || len(all) >= int(total) {
			if total > 0 && len(all) != int(total) {
				return nil, fmt.Errorf("callback total changed while reading: got %d of %d", len(all), total)
			}
			return all, nil
		}
		offset += len(rows)
	}
}

func (s *Service) reconstructDrafts(ctx context.Context, llm textllm.Client,
	callbacks []store.Callback, lines []store.TranscriptLine) ([]store.WorkOrderDraft, error) {
	transcript := transcriptForPrompt(lines)
	budget := s.budget
	if budget <= 0 {
		budget = defaultBudget
	}
	full := buildPromptInput(callbacks, transcript, nil, nil)
	if promptFits(full, budget) {
		return s.ask(ctx, llm, full)
	}
	if !promptFits(buildPromptInput(callbacks, nil, nil, nil), budget) {
		return nil, errors.New("callbacks alone exceed the work order prompt budget")
	}

	var previous []store.WorkOrderDraft
	var priorTranscript []promptLine
	start := 0
	for start < len(transcript) {
		lo, hi := start+1, len(transcript)
		best := start
		var bestInput promptInput
		for lo <= hi {
			mid := (lo + hi) / 2
			input := buildPromptInput(callbacks, transcript[start:mid], draftsForPrompt(previous), priorTranscript)
			if promptFits(input, budget) {
				best, bestInput = mid, input
				lo = mid + 1
			} else {
				hi = mid - 1
			}
		}
		if best == start {
			return nil, errors.New("one transcript line does not fit the work order prompt budget")
		}
		answer, err := s.ask(ctx, llm, bestInput)
		if err != nil {
			return nil, err
		}
		previous = answer
		chunk := transcript[start:best]
		if len(chunk) > transcriptOverlap {
			chunk = chunk[len(chunk)-transcriptOverlap:]
		}
		priorTranscript = append([]promptLine(nil), chunk...)
		start = best
	}
	return previous, nil
}

func (s *Service) ask(ctx context.Context, llm textllm.Client, input promptInput) ([]store.WorkOrderDraft, error) {
	rawInput, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("encode work order prompt: %w", err)
	}
	answer, err := llm.Complete(ctx, textllm.Request{
		System: systemPrompt, User: string(rawInput), JSON: true, DisableThinking: true,
	})
	if err != nil {
		return nil, fmt.Errorf("text model: %w", err)
	}
	drafts, err := parseWorkOrders(answer)
	if err != nil {
		return nil, err
	}
	return drafts, nil
}
