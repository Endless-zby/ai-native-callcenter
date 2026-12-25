// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/rasonyang/ai-native-callcenter/internal/amap"
	"github.com/rasonyang/ai-native-callcenter/internal/egress"
)

// This opt-in probe consumes AMap quota but never places a call or work order.
func TestLiveAMapHotelQueries(t *testing.T) {
	if os.Getenv("AICC_LIVE_AMAP_TEST") != "1" {
		t.Skip("set AICC_LIVE_AMAP_TEST=1 to use the configured AMap credential")
	}
	path := os.Getenv("AICC_LIVE_AMAP_FLOW")
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("provide AICC_LIVE_AMAP_FLOW")
	}
	spec, err := Load(payload)
	if err != nil {
		t.Fatal(err)
	}
	tool, ok := spec.Tools["query_map"]
	if !ok || tool.Kind != ToolKindAMap {
		t.Fatal("flow has no query_map")
	}
	if err := RequireToolSecrets(os.LookupEnv)(spec); err != nil {
		t.Fatal(err)
	}
	allowed, err := egress.ParseAllowList("restapi.amap.com")
	if err != nil {
		t.Fatal(err)
	}
	b := NewBackend("", WithAllowedHosts(allowed))
	queries := []string{
		`{"action":"NEARBY","category":"ATTRACTION"}`,
		`{"action":"PLACE","keyword":"贵阳北站"}`,
		`{"action":"ROUTE","origin":"贵阳北站","destination":"HOTEL","mode":"TRANSIT"}`,
		`{"action":"ROUTE","origin":"贵阳北站","destination":"黔灵山公园","mode":"TRANSIT"}`,
		`{"action":"ROUTE","origin":"贵阳北站","destination":"HOTEL","mode":"DRIVING"}`,
		`{"action":"ROUTE","origin":"贵阳北站","destination":"HOTEL","mode":"WALKING"}`,
		`{"action":"ROUTE","origin":"HOTEL","destination":"龙洞堡机场","mode":"TRANSIT"}`,
		`{"action":"ROUTE","origin":"HOTEL","destination":"B03530Q58H","mode":"TRANSIT"}`,
		`{"action":"ROUTE","origin":"HOTEL","destination":"B0FFLDNQ29","mode":"TRANSIT"}`,
		`{"action":"ROUTE","origin":"贵阳","destination":"小七孔","searchScope":"NATIONWIDE","mode":"DRIVING"}`,
		`{"action":"PLACE","keyword":"钟楼","city":"西安市"}`,
	}
	for _, raw := range queries {
		var args map[string]any
		_ = json.Unmarshal([]byte(raw), &args)
		result, err := b.Call(t.Context(), nil, tool, args, nil)
		if err != nil {
			t.Fatal(err)
		}
		output := result.asToolOutput()
		if !result.IsOK || result.Fields["status"] != "OK" {
			t.Fatalf("query %s: %s", raw, output)
		}
		if strings.Contains(output, "polyline") || len(output) > 15000 {
			t.Fatalf("query result was not compacted (%d bytes)", len(output))
		}
		t.Logf("query %s: status=%v resultBytes=%d", raw, result.Fields["status"], len(output))
	}
}

// TestLiveAMapTransportPolicy exercises the real provider without creating a
// phone call, transfer, or work order. NO_RESULT remains an honest outcome.
func TestLiveAMapTransportPolicy(t *testing.T) {
	if os.Getenv("AICC_LIVE_AMAP_TEST") != "1" {
		t.Skip("set AICC_LIVE_AMAP_TEST=1")
	}
	payload, err := os.ReadFile(os.Getenv("AICC_LIVE_AMAP_FLOW"))
	if err != nil {
		t.Fatal(err)
	}
	spec, err := Load(payload)
	if err != nil {
		t.Fatal(err)
	}
	allowed, err := egress.ParseAllowList("restapi.amap.com")
	if err != nil {
		t.Fatal(err)
	}
	backend := NewBackend("", WithAllowedHosts(allowed))
	actions := &fakeActions{}
	runtime := NewRuntime(NewEngine(spec, LangZH, nil, nil), actions, backend, nil, nil)
	cases := []struct{ name, args string }{
		{"bus stops", `{"action":"NEARBY","category":"BUS_STOP"}`},
		{"subway stations", `{"action":"NEARBY","category":"SUBWAY"}`},
		{"bus route", `{"action":"ROUTE","destination":"龙洞堡机场","mode":"TRANSIT","transitPreference":"BUS_ONLY"}`},
		{"less walking follow-up", `{"action":"ROUTE","reusePreviousRoute":true,"routePreference":"LESS_WALKING"}`},
		{"subway follow-up", `{"action":"ROUTE","reusePreviousRoute":true,"transitPreference":"SUBWAY_ONLY","routePreference":"FASTEST"}`},
		{"fewer transfers", `{"action":"ROUTE","reusePreviousRoute":true,"transitPreference":"ANY","routePreference":"FEWER_TRANSFERS"}`},
		{"driving follow-up", `{"action":"ROUTE","reusePreviousRoute":true,"mode":"DRIVING"}`},
		{"walking follow-up", `{"action":"ROUTE","reusePreviousRoute":true,"mode":"WALKING"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var args map[string]any
			_ = json.Unmarshal([]byte(tc.args), &args)
			result, err := runtime.runAMap(t.Context(), spec.Tools["query_map"], args)
			if err != nil {
				t.Fatal(err)
			}
			a, ok := result.ModelOnly["map"].(amap.Answer)
			if !ok || !result.IsOK || (a.Status != "OK" && a.Status != "NO_RESULT") {
				t.Fatalf("status=%s stage=%s errorCode=%s", a.Status, a.Stage, a.ErrorCode)
			}
			for _, route := range a.Routes {
				for _, step := range route.Steps {
					if step.Kind == "TRANSIT" && ((a.TransitPreference == "BUS_ONLY" && step.TransportMode != "BUS") || (a.TransitPreference == "SUBWAY_ONLY" && step.TransportMode != "SUBWAY")) {
						t.Fatal("hard constraint was not met")
					}
				}
			}
			t.Logf("status=%s mode=%s strategy=%s candidates=%d matches=%d places=%d routes=%d", a.Status, a.Mode, a.Strategy, a.CandidateCount, a.MatchedRouteCount, len(a.Places), len(a.Routes))
		})
	}
	if len(actions.messages) != 0 || len(actions.transfers) != 0 {
		t.Fatal("map query caused a business action")
	}
}
