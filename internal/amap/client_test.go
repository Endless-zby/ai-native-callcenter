// SPDX-License-Identifier: Apache-2.0

package amap

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}
func config() Config {
	return Config{HotelName: "Test Hotel", City: "贵阳市", Location: "106.714542,26.580752", KeySecret: "AMAP_KEY"}
}
func client(f transportFunc) Client {
	return Client{HTTP: &http.Client{Transport: f}, Key: "test-secret-never-output"}
}

func TestMapNearbyCategoryAndDistance(t *testing.T) {
	c := client(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		if r.URL.Host != "restapi.amap.com" || r.URL.Path != "/v3/place/around" || q.Get("types") != "110000" || q.Get("location") != config().Location {
			t.Errorf("incorrect nearby parameters")
		}
		if d, ok := r.Context().Deadline(); !ok || time.Until(d) > 10*time.Second {
			t.Errorf("missing query deadline")
		}
		return response(`{"status":"1","pois":[{"id":"park","name":"公园","location":"106.70,26.58","distance":"1200","address":[],"cityname":"贵阳市"}]}`), nil
	})
	a := c.Query(t.Context(), config(), Query{Action: "NEARBY", Category: "ATTRACTION"})
	if a.Status != "OK" || a.DistanceType != "STRAIGHT_LINE" || len(a.Places) != 1 || a.Places[0].DistanceMeters != 1200 {
		t.Fatalf("answer=%+v", a)
	}
}

func TestMapHotelAndArbitraryEndpoints(t *testing.T) {
	for _, origin := range []string{"HOTEL", "贵阳北站"} {
		t.Run(origin, func(t *testing.T) {
			calls := 0
			c := client(func(r *http.Request) (*http.Response, error) {
				calls++
				q := r.URL.Query()
				if r.URL.Path == "/v3/place/text" {
					name := q.Get("keywords")
					if q.Get("citylimit") != "true" {
						t.Error("city must constrain ambiguous names")
					}
					encoded, _ := json.Marshal(map[string]any{"status": "1", "pois": []map[string]any{{"id": name, "name": name, "location": "106.674554,26.619478", "cityname": "贵阳市"}, {"id": "other", "name": name + "停车场", "location": "106.67,26.61"}}})
					return response(string(encoded)), nil
				}
				if r.URL.Path != "/v3/direction/transit/integrated" || q.Get("city") == "" || q.Get("cityd") == "" || q.Get("date") == "" || q.Get("time") == "" {
					t.Errorf("incorrect transit query")
				}
				if origin == "HOTEL" && q.Get("origin") != config().Location {
					t.Error("hotel origin must use its fixed coordinates")
				}
				return response(transitFixture), nil
			})
			a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Origin: origin, Destination: "黔灵山公园"})
			wantCalls := 3
			if origin == "HOTEL" {
				wantCalls = 2
			}
			if a.Status != "OK" || a.Mode != "TRANSIT" || calls != wantCalls || len(a.Routes) != 1 {
				t.Fatalf("answer=%+v calls=%d", a, calls)
			}
			r := a.Routes[0]
			if len(r.Steps) != 3 || r.Steps[1].Line != "轨道交通1号线(窦官--小孟工业园)" || r.Steps[1].Exit != "G口" {
				t.Errorf("route=%+v", r)
			}
			encoded, _ := json.Marshal(a)
			if strings.Contains(string(encoded), "polyline") || strings.Contains(string(encoded), "test-secret") {
				t.Error("raw geometry or secret leaked")
			}
		})
	}
}

const transitFixture = `{"status":"1","route":{"transits":[{"distance":"5000","duration":"1800","cost":"3.0","walking_distance":"200","segments":[{"walking":{"distance":"100","steps":[{"polyline":"large"}]},"bus":{"buslines":[{"name":"轨道交通1号线(窦官--小孟工业园)","departure_stop":{"name":"贵阳北站"},"arrival_stop":{"name":"喷水池"},"via_num":"4","polyline":"large"}]},"entrance":{"name":"B口"},"exit":{"name":"G口"},"railway":{"via_stops":[]},"taxi":[]},{"walking":{"distance":"100"},"bus":{"buslines":[]},"entrance":[],"exit":[],"railway":{"via_stops":[]}}]}]}}`

func TestMapAmbiguityNeverPlansARoute(t *testing.T) {
	calls := 0
	c := client(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/v3/place/text" {
			t.Error("ambiguous place must not call direction API")
		}
		return response(`{"status":"1","pois":[{"id":"a","name":"北站","location":"106,26","address":"东广场"},{"id":"b","name":"北站","location":"107,26","address":"西广场"}]}`), nil
	})
	a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Origin: "北站", Destination: "HOTEL"})
	if calls != 1 || a.Status != "NEEDS_CLARIFICATION" || a.ClarifyField != "origin" || len(a.Places) != 2 || len(a.Routes) > 0 {
		t.Fatalf("answer=%+v", a)
	}
}

func TestMapSelectedPOIUsesDetail(t *testing.T) {
	c := client(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v3/place/detail" {
			if r.URL.Query().Get("id") != "selected" {
				t.Error("wrong POI id")
			}
			return response(`{"status":"1","pois":[{"id":"selected","name":"北站","location":"106,26","cityname":"贵阳市"}]}`), nil
		}
		return response(transitFixture), nil
	})
	a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Origin: "POI:selected", Destination: "HOTEL"})
	if a.Status != "OK" || a.Origin.ID != "selected" {
		t.Fatalf("answer=%+v", a)
	}
}

func TestMapDrivingAndWalkingAreBounded(t *testing.T) {
	for _, mode := range []string{"DRIVING", "WALKING"} {
		t.Run(mode, func(t *testing.T) {
			c := client(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/v3/direction/"+strings.ToLower(mode) {
					t.Errorf("wrong path %s", r.URL.Path)
				}
				steps := make([]map[string]any, 20)
				for i := range steps {
					steps[i] = map[string]any{"instruction": "继续前行", "distance": "100", "polyline": strings.Repeat("x", 1000)}
				}
				encoded, _ := json.Marshal(map[string]any{"status": "1", "route": map[string]any{"paths": []map[string]any{{"distance": "2000", "duration": "400", "steps": steps}}}})
				return response(string(encoded)), nil
			})
			a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Origin: "HOTEL", Destination: "HOTEL", Mode: mode, IsDetailed: true})
			if a.Status != "OK" || len(a.Routes) != 1 || len(a.Routes[0].Steps) != 10 || !a.Routes[0].HasMoreSteps {
				t.Fatalf("answer=%+v", a)
			}
		})
	}
}

func TestMapFailureNeverReturnsAnInventedRoute(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		err              error
	}{
		{"no places", `{"status":"1","pois":[]}`, "NO_RESULT", nil},
		{"bad key", `{"status":"0","info":"test-secret-never-output","infocode":"10001"}`, "UNAVAILABLE", nil},
		{"bad payload", `not-json`, "UNAVAILABLE", nil},
		{"missing places", `{"status":"1"}`, "UNAVAILABLE", nil},
		{"transport", ``, "UNAVAILABLE", errors.New("https://url?key=test-secret-never-output")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := client(func(*http.Request) (*http.Response, error) { return response(tc.body), tc.err })
			a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Origin: "北站", Destination: "HOTEL"})
			b, _ := json.Marshal(a)
			if a.Status != tc.want || len(a.Routes) > 0 || strings.Contains(string(b), "test-secret") {
				t.Fatalf("answer=%s", b)
			}
		})
	}
}

func TestMapCancellationAndInputValidation(t *testing.T) {
	calls := 0
	c := client(func(r *http.Request) (*http.Response, error) { calls++; return nil, r.Context().Err() })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	a := c.Query(ctx, config(), Query{Action: "NEARBY", Keyword: "餐厅"})
	if a.Status != "UNAVAILABLE" {
		t.Fatalf("cancel=%+v", a)
	}
	before := calls
	for _, q := range []Query{{Action: "UNKNOWN"}, {Action: "ROUTE", Destination: "HOTEL", Mode: "FLYING"}, {Action: "ROUTE"}, {Action: "NEARBY", Category: "INVALID"}, {Action: "PLACE"}} {
		if a := c.Query(t.Context(), config(), q); a.Status != "INVALID_ARGUMENT" {
			t.Errorf("invalid=%+v", a)
		}
	}
	if calls != before {
		t.Error("invalid inputs made network calls")
	}
}

func TestMapConfigurationValidation(t *testing.T) {
	for _, value := range []string{"NaN,26", "106,Inf", "181,26", "106,91", "106", "106,26,1"} {
		cfg := config()
		cfg.Location = value
		if cfg.Validate() == nil {
			t.Errorf("accepted %q", value)
		}
	}
	cfg := config()
	cfg.KeySecret = "plain-text-key"
	if cfg.Validate() == nil {
		t.Error("accepted invalid secret name")
	}
}

func TestMapUnsupportedRailwayIsNotDroppedFromAnItinerary(t *testing.T) {
	c := client(func(*http.Request) (*http.Response, error) {
		return response(strings.Replace(transitFixture, `"via_stops":[]`, `"id":"train","name":"G123","via_stops":[]`, 1)), nil
	})
	a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Origin: "HOTEL", Destination: "HOTEL"})
	if a.Status != "NO_RESULT" || len(a.Routes) > 0 {
		t.Fatalf("answer=%+v", a)
	}
}
