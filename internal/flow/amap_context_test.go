// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/rasonyang/ai-native-callcenter/internal/amap"
)

func TestAMapContextStaysWithinOneCallAndRequiresExplicitReuse(t *testing.T) {
	spec, err := Load([]byte(amapFlow))
	if err != nil {
		t.Fatal(err)
	}
	requests := 0
	backend := NewBackend("", WithSecrets(func(string) (string, bool) { return "secret", true }))
	backend.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		body := `{"status":"1","route":{"transits":[{"distance":"1000","duration":"500","walking_distance":"80","segments":[{"bus":{"buslines":[{"name":"26路","type":"普通公交线路","departure_stop":{"name":"起点"},"arrival_stop":{"name":"终点"}}]}}]}]}}`
		if req.URL.Path == "/v3/direction/driving" {
			body = `{"status":"1","route":{"paths":[{"distance":"1200","duration":"300","steps":[{"instruction":"直行"}]}]}}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	actions := &fakeActions{}
	newCall := func() *Runtime {
		return NewRuntime(NewEngine(spec, LangZH, nil, nil), actions, backend, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}
	first := newCall()
	out, _ := first.Dispatch(t.Context(), "query_map", `{"action":"ROUTE","destination":"HOTEL","transitPreference":"BUS_ONLY","routePreference":"LESS_WALKING"}`)
	if !strings.Contains(out, `"status":"OK"`) {
		t.Fatal(out)
	}
	out, _ = first.Dispatch(t.Context(), "query_map", `{"action":"ROUTE","reusePreviousRoute":true,"mode":"DRIVING"}`)
	if !strings.Contains(out, `"mode":"DRIVING"`) || strings.Contains(out, `"transitPreference":"BUS_ONLY"`) || requests != 2 {
		t.Fatalf("output=%s requests=%d", out, requests)
	}
	out, _ = newCall().Dispatch(t.Context(), "query_map", `{"action":"ROUTE","reusePreviousRoute":true,"mode":"DRIVING"}`)
	if !strings.Contains(out, `"status":"INVALID_ARGUMENT"`) || requests != 2 {
		t.Fatalf("context leaked: %s requests=%d", out, requests)
	}
	out, _ = first.Dispatch(t.Context(), "query_map", `{"action":"ROUTE","mode":"DRIVING"}`)
	if !strings.Contains(out, `"status":"INVALID_ARGUMENT"`) || requests != 2 {
		t.Fatal("unrelated route inherited a destination")
	}
	if len(actions.messages) != 0 || len(actions.transfers) != 0 {
		t.Fatal("map follow-up caused a business action")
	}
}

func TestAMapContextPreservesAndResetsOnlyRequestedFields(t *testing.T) {
	previous := amap.Query{Action: "ROUTE", Origin: "POI:origin", Destination: "POI:destination", OriginCity: "贵阳市", DestinationCity: "遵义市", Mode: "TRANSIT", TransitPreference: "BUS_ONLY", RoutePreference: "LESS_WALKING"}
	cases := []struct {
		name  string
		input amap.Query
		want  amap.Query
	}{
		{"same route fewer transfers", amap.Query{Action: "ROUTE", ReusePreviousRoute: true, RoutePreference: "FEWER_TRANSFERS"}, amap.Query{Action: "ROUTE", Origin: "POI:origin", Destination: "POI:destination", OriginCity: "贵阳市", DestinationCity: "遵义市", Mode: "TRANSIT", TransitPreference: "BUS_ONLY", RoutePreference: "FEWER_TRANSFERS"}},
		{"new destination", amap.Query{Action: "ROUTE", ReusePreviousRoute: true, Destination: "机场"}, amap.Query{Action: "ROUTE", Origin: "POI:origin", Destination: "机场", OriginCity: "贵阳市", Mode: "TRANSIT", TransitPreference: "BUS_ONLY", RoutePreference: "LESS_WALKING"}},
		{"allow subway again", amap.Query{Action: "ROUTE", ReusePreviousRoute: true, TransitPreference: "ANY"}, amap.Query{Action: "ROUTE", Origin: "POI:origin", Destination: "POI:destination", OriginCity: "贵阳市", DestinationCity: "遵义市", Mode: "TRANSIT", TransitPreference: "ANY", RoutePreference: "LESS_WALKING"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := reuseMapRoute(previous, tc.input)
			a, _ := json.Marshal(got)
			b, _ := json.Marshal(tc.want)
			if string(a) != string(b) {
				t.Fatalf("got=%s want=%s", a, b)
			}
		})
	}
}

func TestAMapContextPreservesCityReferenceForFollowup(t *testing.T) {
	place := &amap.Place{Name: "贵州省贵阳市", IsApproximate: true}
	if got := mapEndpoint(place, "贵阳"); got != "贵阳" {
		t.Fatalf("city reference changed: %s", got)
	}
	place = &amap.Place{Name: "机场", Ref: "POI:airport"}
	if got := mapEndpoint(place, "机场"); got != "POI:airport" {
		t.Fatalf("POI ref lost: %s", got)
	}
}
