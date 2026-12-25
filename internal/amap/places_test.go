// SPDX-License-Identifier: Apache-2.0

package amap

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const airportPlaces = `{"status":"1","pois":[{"id":"B035302E3I","name":"贵阳龙洞堡国际机场","cityname":"贵阳市","location":"106.805223,26.537812"},{"id":"B03530Q58H","name":"贵阳龙洞堡国际机场T2航站楼","cityname":"贵阳市","location":"106.800992,26.543926"},{"id":"B0FFLDNQ29","name":"贵阳龙洞堡国际机场T3航站楼","cityname":"贵阳市","location":"106.801904,26.549479"},{"id":"entrance","name":"贵阳龙洞堡国际机场T2航站楼(国内出发)","cityname":"贵阳市","location":"106.799704,26.542846"},{"id":"subway","name":"龙洞堡机场(地铁站)","cityname":"贵阳市","location":"106.799118,26.543749"}]}`

func TestMapFacilityAndSelectedTerminalRegression(t *testing.T) {
	for _, tc := range []struct{ name, destination, wantID string }{
		{"facility", "龙洞堡机场", "B035302E3I"},
		{"T2 bare id", "B03530Q58H", "B03530Q58H"},
		{"T3 bare id", "B0FFLDNQ29", "B0FFLDNQ29"},
		{"T3 reference", "POI:B0FFLDNQ29", "B0FFLDNQ29"},
		{"explicit terminal name", "龙洞堡机场T2航站楼", "B03530Q58H"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			directions := 0
			c := client(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/v3/place/text":
					if isBarePOIID(tc.destination) || strings.HasPrefix(tc.destination, "POI:") {
						t.Error("selected POI id was sent to keyword search")
					}
					return response(airportPlaces), nil
				case "/v3/place/detail":
					if r.URL.Query().Get("id") != tc.wantID {
						t.Error("wrong detail id")
					}
					return response(airportPlaces), nil
				default:
					directions++
					return response(transitFixture), nil
				}
			})
			a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Destination: tc.destination})
			if a.Status != "OK" || directions != 1 || a.Destination.ID != tc.wantID || a.Destination.Ref != "POI:"+tc.wantID {
				t.Fatalf("answer=%+v directions=%d", a, directions)
			}
		})
	}
}

func TestMapSearchCityAndScope(t *testing.T) {
	for _, tc := range []struct {
		name, city string
		scope      SearchScope
	}{
		{"hotel default", "", ""},
		{"explicit city", "西安市", ""},
		{"known outside destination", "", SearchScopeNationwide},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, action := range []string{"PLACE", "ROUTE", "NEARBY"} {
				c := client(func(r *http.Request) (*http.Response, error) {
					if r.URL.Path == "/v3/place/text" {
						want := tc.city
						if want == "" && tc.scope != SearchScopeNationwide {
							want = config().City
						}
						if r.URL.Query().Get("city") != want || (r.URL.Query().Get("citylimit") == "true") != (want != "") {
							t.Errorf("wrong city restriction: %v", r.URL.Query())
						}
						return response(`{"status":"1","pois":[{"id":"p","name":"钟楼","cityname":"西安市","location":"108.94,34.26"}]}`), nil
					}
					if r.URL.Path == "/v3/place/around" {
						return response(`{"status":"1","pois":[]}`), nil
					}
					return response(transitFixture), nil
				})
				q := Query{Action: action, Keyword: "钟楼", Destination: "钟楼", City: tc.city, DestinationCity: tc.city, SearchScope: tc.scope}
				if action == "NEARBY" {
					q.Origin, q.OriginCity = "钟楼", tc.city
				}
				a := c.Query(t.Context(), config(), q)
				if a.Status != "OK" && !(action == "NEARBY" && a.Status == "NO_RESULT") {
					t.Fatalf("%s answer=%+v", action, a)
				}
			}
		})
	}
}

func TestMapNoSilentNationalFallbackOrWrongPOI(t *testing.T) {
	for _, name := range []string{"北站", "B0FFLDNQ29", "POI:B0FFLDNQ29"} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			c := client(func(r *http.Request) (*http.Response, error) {
				calls++
				if name == "北站" && r.URL.Query().Get("citylimit") != "true" {
					t.Error("generic local name expanded nationally")
				}
				return response(`{"status":"1","pois":[{"id":"other","name":"无关商户","location":"106,26"}]}`), nil
			})
			a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Destination: name})
			if calls != 1 || a.Status != "NO_RESULT" || a.Stage != QueryStagePlaceResolution || a.ErrorCode != "PLACE_NOT_FOUND" || a.NextAction != NextActionClarifyPlace || len(a.Routes) != 0 {
				t.Fatalf("answer=%+v calls=%d", a, calls)
			}
		})
	}
}

func TestMapBranchesAndMultipleFacilitiesStayAmbiguous(t *testing.T) {
	for _, names := range [][]string{{"人民公园(东区)", "人民公园(西区)"}, {"贵阳北站", "贵阳北站"}, {"西安钟楼", "北京钟楼"}} {
		places := []Place{{Name: names[0]}, {Name: names[1]}}
		keyword := "人民公园"
		if names[0] == "贵阳北站" {
			keyword = "北站"
		} else if names[0] == "西安钟楼" {
			keyword = "钟楼"
		}
		if got := selectPlaces(places, keyword, "贵阳市", ""); len(got) != 2 {
			t.Errorf("arbitrary candidate selected: %+v", got)
		}
	}
}

func TestMapCrossCityRoutePreservesEndpoints(t *testing.T) {
	c := client(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/v3/geocode/geo":
			return response(`{"status":"1","geocodes":[{"formatted_address":"贵州省贵阳市","city":"贵阳市","level":"市","location":"106.63,26.65"}]}`), nil
		case "/v3/place/text":
			if r.URL.Query().Get("city") != "" {
				t.Error("known outside destination constrained to hotel city")
			}
			return response(`{"status":"1","pois":[{"id":"p","name":"荔波小七孔景区","cityname":"黔南布依族苗族自治州","adname":"荔波县","location":"107.76,25.26"}]}`), nil
		case "/v3/direction/driving":
			if r.URL.Query().Get("origin") != "106.63,26.65" || r.URL.Query().Get("destination") != "107.76,25.26" {
				t.Error("explicit endpoints replaced by the hotel or a local match")
			}
			return response(`{"status":"1","route":{"paths":[{"distance":"260000","duration":"13000","steps":[{"instruction":"沿高速行驶"}]}]}}`), nil
		}
		t.Fatalf("unexpected path %s", r.URL.Path)
		return nil, nil
	})
	a := c.Query(t.Context(), config(), Query{Action: "ROUTE", Origin: "贵阳", Destination: "小七孔", SearchScope: SearchScopeNationwide, Mode: "DRIVING"})
	if a.Status != "OK" || !a.IsCrossCity || !a.Origin.IsApproximate || a.Destination.Name != "荔波小七孔景区" || !strings.Contains(a.Message, "city-centre reference") || len(a.Routes[0].Steps) != 0 {
		b, _ := json.Marshal(a)
		t.Fatalf("answer=%s", b)
	}
}
