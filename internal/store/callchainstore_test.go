// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/callchain"
	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
)

func TestCallChainFilterPlaceholdersDoNotCollide(t *testing.T) {
	from := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	agent := uuid.New()
	where, args := summaryWhere(callchain.Filter{
		From: &from, Number: "2123", AgentID: &agent,
	})
	if len(args) != 4 {
		t.Fatalf("args = %d, want 4 (from, number, agent, agent)", len(args))
	}
	if strings.Contains(where, "$5") {
		t.Fatalf("where = %q, contains a placeholder with no argument", where)
	}
	if !strings.Contains(where, "s.started_at >= $1") || !strings.Contains(where, "lower($2)") ||
		!strings.Contains(where, "s.primary_agent_id = $3") ||
		!strings.Contains(where, "$4 = ANY(s.agent_ids)") {
		t.Fatalf("where = %q, placeholders did not stay aligned with args", where)
	}
}

func TestCallChainPrimaryIssueFilterUsesAny(t *testing.T) {
	codes := []string{"MEDIA_NO_INBOUND_BEFORE_OPENING", "SIP_UPSTREAM_FAILURE"}
	where, args := summaryWhere(callchain.Filter{PrimaryIssueCodes: codes})
	if where != " WHERE s.primary_issue_code = ANY($1)" {
		t.Fatalf("where = %q, want a primary-issue ANY condition", where)
	}
	if len(args) != 1 || !slices.Equal(args[0].([]string), codes) {
		t.Fatalf("args = %v, want the issue list", args)
	}
}

func TestCallChainCallIDIgnoresOtherFilters(t *testing.T) {
	callID := uuid.MustParse("0199f3a2-7c41-7d22-9b1e-000000000001")
	from := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	to := from.Add(24 * time.Hour)
	hasError := true
	where, args := summaryWhere(callchain.Filter{
		CallID:   &callID,
		From:     &from,
		To:       &to,
		Callers:  []string{"3501"},
		Callees:  []string{"8003"},
		Verdict:  "NO_SERVICE",
		HasError: &hasError,
	})
	if len(args) != 1 || where != " WHERE s.call_id = $1" {
		t.Fatalf("where = %q, args = %v; want only the call ID filter", where, args)
	}
	if args[0] != callID {
		t.Fatalf("arg = %v, want %v", args[0], callID)
	}
}

func TestCallChainStatCategoryAndCategoryFilters(t *testing.T) {
	hasError := true
	hasWarningOnly := true
	where, args := summaryWhere(callchain.Filter{
		HasError: &hasError, HasWarningOnly: &hasWarningOnly, AnomalyCategory: "MEDIA",
	})
	if len(args) != 3 {
		t.Fatalf("args = %d, want 3 (hasError, hasWarningOnly, anomalyCategory)", len(args))
	}
	for _, condition := range []string{
		"a.category = $1",
		"(s.error_count > 0 AND s.verdict <> 'BACKOFFICE_ONLY') = $2",
		"(s.warn_count > 0 AND s.error_count = 0 AND s.verdict <> 'BACKOFFICE_ONLY') = $3",
	} {
		if !strings.Contains(where, condition) {
			t.Fatalf("where = %q, missing %q", where, condition)
		}
	}
}

func TestCallChainStoreRoundTripAndIdempotency(t *testing.T) {
	_, _, pool := workspaceStore(t)
	ctx := context.Background()
	st := &Store{Pool: pool, Queries: queries.New(pool)}
	chain := st.CallChain()

	callID := uuid.Must(uuid.NewV7())
	base := time.Date(2026, 12, 23, 9, 5, 53, 0, time.UTC)
	cdr := CDR{
		CallID: callID, StartedAt: base, AnsweredAt: base, EndedAt: base.Add(30 * time.Second),
		CallType: "INBOUND", FromNumber: "2123", ToNumber: "8003", DID: "8003",
		Status: CDRStatusAnswered, HangupCause: "NORMAL_CLEARING", BotSec: 30, TotalSec: 30,
	}
	if err := st.Ledger().InsertCDR(ctx, cdr); err != nil {
		t.Fatalf("insert CDR: %v", err)
	}
	gotCDR, ok, err := chain.CallChainCDR(ctx, callID)
	if err != nil || !ok {
		t.Fatalf("CallChainCDR = %v, %v", gotCDR, err)
	}
	if gotCDR.FromNumber != "2123" || gotCDR.BotSec != 30 {
		t.Fatalf("CDR = %+v, want the inserted caller and botSec", gotCDR)
	}
	ids, err := chain.CallChainCDRIDsSince(ctx, base.Add(-time.Minute), base.Add(time.Minute))
	if err != nil || len(ids) != 1 || ids[0] != callID {
		t.Fatalf("CDRIDsSince = %v, %v; want [%s]", ids, err, callID)
	}

	events := []callchain.Event{
		{
			CallID: callID, Key: "aicc:test:1", OccurredAt: base, Stage: callchain.StageCall,
			Code: callchain.EventCallInvited, Source: "AICC", SourceRole: "FS", TargetRole: "AI_UAS",
			Transport: "SIP", Protocol: "INVITE",
			Attributes: map[string]any{"ani": "2123", "did": "8003", "sipCallId": "sip-test"},
		},
		{
			CallID: callID, Key: "aicc:test:2", OccurredAt: base.Add(time.Second),
			Stage: callchain.StageMedia, Code: callchain.EventFirstMedia, Source: "AICC",
			SourceRole: "CALLER", TargetRole: "AI_UAS", Transport: "RTP",
			Attributes: map[string]any{"answerToFirstMediaMs": 100},
		},
		{
			CallID: callID, Key: "aicc:test:3", OccurredAt: base.Add(30 * time.Second),
			Stage: callchain.StageHangup, Code: callchain.EventCallerLegEnded, Source: "AICC",
			SourceRole: "CALLER", TargetRole: "AI_UAS", Transport: "SIP",
		},
		{
			CallID: callID, Key: "aicc:test:4", OccurredAt: base.Add(31 * time.Second),
			Stage: callchain.StagePostCall, Code: callchain.EventRClawSync, Source: "AICC",
			SourceRole: "AICC", TargetRole: "RCLAW", Transport: "HTTP",
			Attributes: map[string]any{"result": "UNKNOWN", "reason": "HTTP 500", "callbackCount": 1},
		},
	}
	for i := 0; i < 2; i++ {
		if err := chain.IngestEvents(ctx, events); err != nil {
			t.Fatalf("IngestEvents pass %d: %v", i+1, err)
		}
	}
	loaded, err := chain.LoadEvents(ctx, callID)
	if err != nil {
		t.Fatalf("LoadEvents: %v", err)
	}
	if len(loaded) != len(events) {
		t.Fatalf("loaded %d events, want %d after a duplicate ingest", len(loaded), len(events))
	}

	summary, anomalies := callchain.BuildSummary(callID, loaded, &gotCDR, nil)
	if summary.Verdict != callchain.VerdictBackofficeOnly {
		t.Fatalf("verdict = %q, want %q", summary.Verdict, callchain.VerdictBackofficeOnly)
	}
	if len(anomalies) != 1 || anomalies[0].Code != callchain.CodeRClawSyncFailed {
		t.Fatalf("anomalies = %v, want the RClaw failure", anomalies)
	}
	for i := 0; i < 2; i++ {
		if err := chain.SaveResult(ctx, summary, anomalies); err != nil {
			t.Fatalf("SaveResult pass %d: %v", i+1, err)
		}
	}

	got, err := chain.GetSummary(ctx, callID)
	if err != nil {
		t.Fatalf("GetSummary: %v", err)
	}
	if got.PrimaryIssueCode != callchain.CodeRClawSyncFailed || got.AbnormalCount != 1 ||
		got.WarnCount != 0 || got.ErrorCount != 1 ||
		got.FirstMediaMs == nil || *got.FirstMediaMs != 100 || got.SIPCallID != "sip-test" {
		t.Fatalf("summary = %+v", got)
	}
	if got.AgentIDs == nil {
		t.Fatal("agent_ids scanned as nil instead of an empty uuid array")
	}
	storedAnomalies, err := chain.ListAnomalies(ctx, callID)
	if err != nil {
		t.Fatalf("ListAnomalies: %v", err)
	}
	if len(storedAnomalies) != 1 || storedAnomalies[0].Code != callchain.CodeRClawSyncFailed {
		t.Fatalf("stored anomalies = %v", storedAnomalies)
	}
	items, total, err := chain.ListSummaries(ctx, callchain.Filter{Verdict: callchain.VerdictBackofficeOnly})
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("ListSummaries = %d rows, total %d, err %v", len(items), total, err)
	}
	stats, err := chain.Stats(ctx, callchain.Filter{})
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Total != 1 || stats.Verdicts[callchain.VerdictBackofficeOnly] != 1 ||
		stats.AnomalyCodes[callchain.CodeRClawSyncFailed] != 1 {
		t.Fatalf("stats = %+v", stats)
	}

	if err := chain.SetState(ctx, "log:test", "42:7"); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if value, ok, err := chain.GetState(ctx, "log:test"); err != nil || !ok || value != "42:7" {
		t.Fatalf("GetState = %q, %v, %v", value, ok, err)
	}
}
