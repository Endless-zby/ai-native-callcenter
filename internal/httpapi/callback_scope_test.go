// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/catalog"
	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
)

// A callback belongs to one queue. An agent reads its queue, a supervisor
// reads every assigned queue, and only an administrator reads the rows filed
// on a number with no fallback queue. The claim endpoint applies the same
// boundary, so hiding a row from the list is not hiding it from the API.
func TestCallbacksAreScopedToStaffedQueues(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	newQueue := func(name, ext string) catalog.Queue {
		q := catalog.NewQueue()
		q.Name, q.ExtNumber = name, ext
		out, err := f.st.Catalog().CreateQueue(ctx, q, 0, 0)
		if err != nil {
			t.Fatalf("create queue %s: %v", name, err)
		}
		return out
	}
	qA, qB := newQueue("scope_a", "7100"), newQueue("scope_b", "7101")
	for _, staff := range []struct {
		queue uuid.UUID
		agent uuid.UUID
	}{{qA.ID, f.agent.agentID}, {qB.ID, f.other.agentID}} {
		if err := f.st.Queries.SetQueueAgent(ctx, queries.SetQueueAgentParams{
			QueueID: staff.queue, AgentID: staff.agent, Level: 1, Position: 1,
		}); err != nil {
			t.Fatalf("staff queue: %v", err)
		}
	}

	mk := func(queue *uuid.UUID, message string) uuid.UUID {
		cb, err := f.st.Ledger().InsertCallback(ctx, nil, queue, "18600000000", message)
		if err != nil {
			t.Fatalf("insert callback: %v", err)
		}
		return cb.ID
	}
	cbA := mk(&qA.ID, "A")
	cbB := mk(&qB.ID, "B")
	cbNone := mk(nil, "no queue")
	admin := f.seedAdmin()

	list := func(cookie string) map[uuid.UUID]bool {
		req := httptest.NewRequest(http.MethodGet, f.server.URL+"/api/v1/callbacks", nil)
		req.AddCookie(&http.Cookie{Name: "aicc_session", Value: cookie})
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("list callbacks: %v", err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("list callbacks: status %d", res.StatusCode)
		}
		var body struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
			t.Fatalf("decode callbacks: %v", err)
		}
		seen := make(map[uuid.UUID]bool, len(body.Items))
		for _, item := range body.Items {
			id, err := uuid.Parse(item.ID)
			if err != nil {
				t.Fatalf("callback id: %v", err)
			}
			seen[id] = true
		}
		return seen
	}

	gotA := list(f.agent.cookie)
	if !gotA[cbA] || gotA[cbB] || gotA[cbNone] {
		t.Errorf("agent A sees %v; want only its own queue's callback", gotA)
	}
	gotB := list(f.other.cookie)
	if !gotB[cbB] || gotB[cbA] || gotB[cbNone] {
		t.Errorf("agent B sees %v; want only its own queue's callback", gotB)
	}
	gotAdmin := list(admin)
	for _, id := range []uuid.UUID{cbA, cbB, cbNone} {
		if !gotAdmin[id] {
			t.Errorf("admin does not see %s", id)
		}
	}

	supervisor := f.seedSupervisor("scope_sup", 1020)
	gotSup := list(supervisor)
	if !gotSup[cbA] || !gotSup[cbB] || gotSup[cbNone] {
		t.Errorf("supervisor sees %v; want every assigned callback and no unassigned one", gotSup)
	}

	claim := func(cookie string, id uuid.UUID) int {
		req := httptest.NewRequest(http.MethodPost, f.server.URL+"/api/v1/callbacks/"+id.String()+"/claim", nil)
		req.Header.Set("X-AICC-Csrf", "1")
		req.AddCookie(&http.Cookie{Name: "aicc_session", Value: cookie})
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("claim: %v", err)
		}
		defer res.Body.Close()
		return res.StatusCode
	}
	if code := claim(f.agent.cookie, cbB); code != http.StatusNotFound {
		t.Errorf("claiming another queue's callback = %d, want 404", code)
	}
	if code := claim(f.agent.cookie, cbA); code != http.StatusOK {
		t.Errorf("claiming own queue's callback = %d, want 200", code)
	}
	if code := claim(admin, cbNone); code != http.StatusOK {
		t.Errorf("admin claiming an unassigned callback = %d, want 200", code)
	}
}
