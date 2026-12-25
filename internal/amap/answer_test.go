// SPDX-License-Identifier: Apache-2.0

package amap

import (
	"net/http"
	"strings"
	"testing"
)

func TestMapMissingRouteOffersDrivingWithoutInventingIt(t *testing.T) {
	calls := 0
	c := client(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/v3/direction/transit/integrated" {
			t.Error("must not silently query a different travel mode")
		}
		return response(`{"status":"1","route":{"transits":[]}}`), nil
	})
	a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Origin: "HOTEL", Destination: "HOTEL"})
	if calls != 1 || a.Status != "NO_RESULT" || a.Stage != QueryStageRoutePlanning || a.NextAction != NextActionOfferDriving || a.ErrorCode != "NO_SUPPORTED_ROUTE" || len(a.Routes) != 0 || a.Origin == nil || a.Destination == nil {
		t.Fatalf("answer=%+v calls=%d", a, calls)
	}
}

func TestMapAmbiguityIsNotANoRouteAnswer(t *testing.T) {
	c := client(func(*http.Request) (*http.Response, error) {
		return response(`{"status":"1","pois":[{"id":"a","name":"人民公园(东区)","location":"106,26"},{"id":"b","name":"人民公园(西区)","location":"107,26"}]}`), nil
	})
	a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Destination: "人民公园"})
	if a.Stage != QueryStagePlaceResolution || a.Status != "NEEDS_CLARIFICATION" || a.NextAction != NextActionClarifyPlace || a.ErrorCode != "AMBIGUOUS_PLACE" || !strings.Contains(a.Message, "no route was queried") {
		t.Fatalf("answer=%+v", a)
	}
}

func TestMapFirstAnswerContainsOneCompleteTransitRoute(t *testing.T) {
	doc := strings.Replace(transitFixture, `}]}}`, `},{"distance":"2000","duration":"1000","segments":[{"bus":{"buslines":[{"name":"备用公交","departure_stop":{"name":"起点"},"arrival_stop":{"name":"终点"}}]}}]}]}}`, 1)
	c := client(func(*http.Request) (*http.Response, error) { return response(doc), nil })
	a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Origin: "HOTEL", Destination: "HOTEL"})
	if a.Status != "OK" || len(a.Routes) != 1 || len(a.Routes[0].Steps) != 3 || a.Routes[0].WalkingMeters != 200 || a.Routes[0].Steps[1].Exit != "G口" {
		t.Fatalf("answer=%+v", a)
	}
}

func TestMapDrivingSummaryAndRequestedDetails(t *testing.T) {
	for _, detailed := range []bool{false, true} {
		c := client(func(*http.Request) (*http.Response, error) {
			return response(`{"status":"1","route":{"paths":[{"distance":"12000","duration":"1234","steps":[{"instruction":"前方左转"},{"instruction":"前方右转"}]}]}}`), nil
		})
		a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Origin: "HOTEL", Destination: "HOTEL", Mode: "DRIVING", IsDetailed: detailed})
		if a.Status != "OK" || len(a.Routes) != 1 || a.Routes[0].DurationSec != 1234 || a.Routes[0].FareYuan != "" || (len(a.Routes[0].Steps) > 0) != detailed {
			t.Fatalf("detailed=%v answer=%+v", detailed, a)
		}
	}
}
