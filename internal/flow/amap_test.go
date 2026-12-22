// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

const amapFlow = `{"specVersion":"v2","id":"map_test","global":{"persona":"Hotel assistant."},"initialNode":"ask","nodes":{"ask":{"instruction":"Answer questions.","tools":["query_map","take_message"]}},"tools":{"query_map":{"kind":"amap","description":"Query maps.","parameters":{"type":"object","properties":{"action":{"type":"string"}},"required":["action"]},"amap":{"hotelName":"Test Hotel","city":"贵阳市","location":"106.714542,26.580752","keySecret":"AMAP_KEY"}}}}`

func TestAMapFlowDispatchKeepsQueriesOutOfWorkOrdersAndSlots(t *testing.T) {
	spec, err := Load([]byte(amapFlow))
	if err != nil {
		t.Fatal(err)
	}
	server := newTestBackend(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/place/around" || r.URL.Query().Get("key") != "not-in-the-flow" {
			t.Error("incorrect map request")
		}
		_, _ = io.WriteString(w, `{"status":"1","pois":[{"name":"公园","id":"p","location":"106.71,26.58","distance":"100"}]}`)
	})
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	backend := NewBackend(server.URL, WithPinnedBase(), WithSecrets(func(name string) (string, bool) { return "not-in-the-flow", name == "AICC_TOOL_SECRET_AMAP_KEY" }))
	actions := &fakeActions{}
	r := NewRuntime(NewEngine(spec, LangZH, nil, log), actions, backend, nil, log)
	if !r.IsHTTPTool("query_map") || !strings.Contains(r.Instructions(), "只调用工具") {
		t.Fatal("map queries must use the existing wait-line lifecycle")
	}
	out, moved := r.Dispatch(t.Context(), "query_map", `{"action":"NEARBY","category":"ATTRACTION"}`)
	if !IsToolOutputOK(out) || moved != "" || !strings.Contains(out, `"source":"AMAP"`) {
		t.Fatalf("output=%s moved=%s", out, moved)
	}
	for _, v := range r.Engine().Slots() {
		if s, ok := v.(string); ok && strings.Contains(s, "公园") {
			t.Error("place content leaked into pinned slots")
		}
	}
	if strings.Contains(logs.String(), "not-in-the-flow") || len(actions.messages) > 0 || len(actions.transfers) > 0 {
		t.Fatal("query leaked a credential or caused a business action")
	}
}

func TestAMapFlowValidationAndPublishSecrets(t *testing.T) {
	spec, err := Load([]byte(amapFlow))
	if err != nil {
		t.Fatal(err)
	}
	missing := MissingSecrets(spec, func(string) (string, bool) { return "", false })
	if len(missing) != 1 || !strings.Contains(missing[0], "AICC_TOOL_SECRET_AMAP_KEY") {
		t.Fatalf("missing=%v", missing)
	}
	for _, edit := range [][2]string{{`"location":"106.714542,26.580752"`, `"location":"bad"`}, {`"keySecret":"AMAP_KEY"`, `"keySecret":"plain-key"`}, {`"kind":"amap"`, `"kind":"http"`}, {`"keySecret":"AMAP_KEY"`, `"keySecret":"AMAP_KEY","timeoutMs":20000`}, {`"amap":{`, `"http":{"path":"/x"},"amap":{`}} {
		if _, err := Load([]byte(strings.Replace(amapFlow, edit[0], edit[1], 1))); err == nil {
			t.Errorf("invalid flow accepted: %s", edit[1])
		}
	}
}
