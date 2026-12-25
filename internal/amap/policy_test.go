// SPDX-License-Identifier: Apache-2.0

package amap

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func policyRoute(mode string, duration, walking int, names ...string) map[string]any {
	var segments []any
	for _, name := range names {
		kind := "普通公交线路"
		if mode == "SUBWAY" {
			kind = "地铁线路"
		}
		segments = append(segments, map[string]any{"bus": map[string]any{"buslines": []any{map[string]any{"type": kind, "name": name, "departure_stop": map[string]any{"name": "换乘站(新华路)"}, "arrival_stop": map[string]any{"name": "终点站"}}}}})
	}
	return map[string]any{"distance": 10000, "duration": duration, "walking_distance": walking, "segments": segments}
}

func policyFixture(routes ...map[string]any) string {
	b, _ := json.Marshal(map[string]any{"status": "1", "route": map[string]any{"transits": routes}})
	return string(b)
}

func TestMapPolicyFiltersBeforeLimitingAndForwardsConstraints(t *testing.T) {
	body := policyFixture(policyRoute("SUBWAY", 100, 20, "轨道交通1号线"), policyRoute("SUBWAY", 200, 40, "轨道交通2号线"), policyRoute("BUS", 1200, 400, "26路", "216路"))
	for _, tc := range []struct{ preference, strategy, mode string }{{"BUS_ONLY", "5", "BUS"}, {"SUBWAY_ONLY", "0", "SUBWAY"}} {
		t.Run(tc.preference, func(t *testing.T) {
			c := client(func(r *http.Request) (*http.Response, error) {
				if r.URL.Query().Get("strategy") != tc.strategy {
					t.Errorf("strategy=%s", r.URL.Query().Get("strategy"))
				}
				return response(body), nil
			})
			a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Destination: "HOTEL", TransitPreference: tc.preference})
			if a.Status != "OK" || len(a.Routes) != 1 || a.CandidateCount != 3 || a.Routes[0].Steps[0].TransportMode != tc.mode {
				t.Fatalf("answer=%+v", a)
			}
			if a.Routes[0].Steps[0].BoardAt != "换乘站(新华路)" {
				t.Fatal("stop name was shortened")
			}
		})
	}
}

func TestMapPolicyRanksAllMatchingCandidates(t *testing.T) {
	body := policyFixture(policyRoute("BUS", 600, 900, "1路", "2路"), policyRoute("BUS", 1200, 300, "3路"), policyRoute("BUS", 1500, 100, "4路", "5路"))
	for _, tc := range []struct{ preference, strategy, line string }{{"FASTEST", "0", "1路"}, {"LESS_WALKING", "3", "4路"}, {"FEWER_TRANSFERS", "2", "3路"}} {
		t.Run(tc.preference, func(t *testing.T) {
			c := client(func(r *http.Request) (*http.Response, error) {
				if r.URL.Query().Get("strategy") != tc.strategy {
					t.Error("wrong provider strategy")
				}
				return response(body), nil
			})
			a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Destination: "HOTEL", RoutePreference: tc.preference})
			if a.Status != "OK" || len(a.Routes) != 1 || a.Routes[0].Steps[0].Line != tc.line {
				t.Fatalf("answer=%+v", a)
			}
		})
	}
	c := client(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("strategy") != "5" {
			t.Error("hard constraint must precede soft preference")
		}
		return response(body), nil
	})
	a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Destination: "HOTEL", TransitPreference: "BUS_ONLY", RoutePreference: "LESS_WALKING", IsDetailed: true})
	if len(a.Routes) != 2 || a.Routes[0].WalkingMeters != 100 {
		t.Fatalf("answer=%+v", a)
	}
}

func TestMapPolicyRejectsConflictsWithoutNetwork(t *testing.T) {
	c := client(func(*http.Request) (*http.Response, error) { t.Fatal("invalid query reached network"); return nil, nil })
	cases := []Query{
		{Action: "NEARBY", Keyword: "公交站", Category: "SUBWAY"},
		{Action: "PLACE", Keyword: "地铁站", Category: "BUS_STOP"},
		{Action: "NEARBY", Keyword: "公交站", Mode: "TRANSIT"},
		{Action: "ROUTE", Destination: "HOTEL", Category: "FOOD"},
		{Action: "ROUTE", Destination: "HOTEL", Mode: "DRIVING", TransitPreference: "BUS_ONLY"},
		{Action: "ROUTE", Destination: "HOTEL", Mode: "WALKING", RoutePreference: "FEWER_TRANSFERS"},
		{Action: "ROUTE", Destination: "HOTEL", TransitPreference: "INVALID"},
		{Action: "ROUTE", Destination: "HOTEL", RoutePreference: "INVALID"},
		{Action: "ROUTE", ReusePreviousRoute: true},
	}
	for _, q := range cases {
		a := c.Query(t.Context(), config(), q)
		if a.Status != "INVALID_ARGUMENT" || a.ErrorCode != "INVALID_QUERY" || a.NextAction != NextActionCorrectQuery || len(a.Routes) > 0 || !strings.Contains(a.Message, "No map lookup ran") {
			t.Fatalf("q=%+v answer=%+v", q, a)
		}
	}
}

func TestMapPolicyStationCategoriesAndKeywordFallback(t *testing.T) {
	for _, tc := range []struct{ category, keyword, types string }{
		{"BUS_STOP", "", "150700"}, {"SUBWAY", "", "150500"}, {"RAILWAY_STATION", "", "150200"}, {"AIRPORT", "", "150100"}, {"PARKING", "", "150900"}, {"ALL", "公交站", ""},
	} {
		t.Run(tc.category, func(t *testing.T) {
			c := client(func(r *http.Request) (*http.Response, error) {
				if r.URL.Query().Get("types") != tc.types || r.URL.Query().Get("location") != config().Location {
					t.Error("incorrect nearby category/centre")
				}
				return response(`{"status":"1","pois":[]}`), nil
			})
			a := c.Query(t.Context(), config(), Query{Action: "NEARBY", Category: tc.category, Keyword: tc.keyword})
			if a.Status != "NO_RESULT" || !strings.Contains(a.Message, "does not prove none exist") {
				t.Fatalf("answer=%+v", a)
			}
		})
	}
}

func TestMapPolicyNeverRelaxesHardConstraintOrAcceptsUnknownMode(t *testing.T) {
	unknown := policyRoute("BUS", 800, 100, "未分类线路")
	unknown["segments"] = []any{map[string]any{"bus": map[string]any{"buslines": []any{map[string]any{"name": "未分类线路", "type": "未知线路", "departure_stop": map[string]any{"name": "起点"}, "arrival_stop": map[string]any{"name": "终点"}}}}}}
	body := policyFixture(policyRoute("SUBWAY", 600, 200, "轨道交通2号线"), unknown)
	calls := 0
	c := client(func(*http.Request) (*http.Response, error) { calls++; return response(body), nil })
	a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Destination: "HOTEL", TransitPreference: "BUS_ONLY"})
	if calls != 1 || a.Status != "NO_RESULT" || a.ErrorCode != "NO_MATCHING_ROUTE" || len(a.Routes) > 0 || !strings.Contains(a.Message, "without consent") {
		t.Fatalf("answer=%+v calls=%d", a, calls)
	}
}

func TestMapPolicySpeechDescribesWalkingAsPartOfTransit(t *testing.T) {
	c := client(func(*http.Request) (*http.Response, error) { return response(transitFixture), nil })
	for _, detailed := range []bool{false, true} {
		a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Destination: "HOTEL", IsDetailed: detailed})
		if !strings.Contains(a.Message, "including about X") || !strings.Contains(a.Message, "walkingMeters") || !strings.Contains(a.Message, "full boarding/alighting") {
			t.Fatalf("answer=%+v", a)
		}
	}
}

func TestMapPolicyChecksEveryLegAndSegmentAlternative(t *testing.T) {
	mixed := policyRoute("BUS", 700, 200, "26路", "轨道交通1号线")
	segments := mixed["segments"].([]any)
	second := segments[1].(map[string]any)["bus"].(map[string]any)["buslines"].([]any)
	second[0].(map[string]any)["type"] = "地铁线路"
	c := client(func(*http.Request) (*http.Response, error) { return response(policyFixture(mixed)), nil })
	a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Destination: "HOTEL", TransitPreference: "BUS_ONLY"})
	if a.Status != "NO_RESULT" {
		t.Fatalf("mixed route accepted as bus-only: %+v", a)
	}
	alternate := map[string]any{"name": "27路", "type": "普通公交线路", "departure_stop": map[string]any{"name": "换乘站(新华路)"}, "arrival_stop": map[string]any{"name": "终点站"}}
	segments[1].(map[string]any)["bus"].(map[string]any)["buslines"] = append(second, alternate)
	a = c.Query(t.Context(), config(), Query{Action: "ROUTE", Destination: "HOTEL", TransitPreference: "BUS_ONLY"})
	if a.Status != "OK" || a.Routes[0].Steps[1].Line != "27路" {
		t.Fatalf("matching segment alternative lost: %+v", a)
	}
}

func TestMapPolicyUsesEachHotelOwnLocationAndCity(t *testing.T) {
	for _, cfg := range []Config{
		{HotelName: "Hotel A", City: "贵阳市", Location: "106.714542,26.580752", KeySecret: "AMAP_KEY"},
		{HotelName: "Hotel B", City: "西安市", Location: "108.94,34.26", KeySecret: "AMAP_KEY"},
	} {
		t.Run(cfg.HotelName, func(t *testing.T) {
			c := client(func(req *http.Request) (*http.Response, error) {
				if req.URL.Query().Get("location") != cfg.Location {
					t.Fatal("another hotel's coordinates were used")
				}
				return response(`{"status":"1","pois":[]}`), nil
			})
			a := c.Query(t.Context(), cfg, Query{Action: "NEARBY", Category: "BUS_STOP"})
			if a.Origin == nil || a.Origin.Name != cfg.HotelName || a.Origin.City != cfg.City {
				t.Fatalf("answer=%+v", a)
			}
		})
	}
}
