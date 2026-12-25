// SPDX-License-Identifier: Apache-2.0

// Package amap resolves places and returns bounded, spoken-route summaries.
package amap

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rasonyang/ai-native-callcenter/internal/egress"
)

const BaseURL = "https://restapi.amap.com"

// Config belongs to one hotel; the credential itself never belongs to a flow.
type Config struct {
	HotelName string `json:"hotelName"`
	City      string `json:"city"`
	Location  string `json:"location"`
	KeySecret string `json:"keySecret"`
	TimeoutMs int    `json:"timeoutMs,omitempty"`
}

func (c Config) Validate() error {
	if strings.TrimSpace(c.HotelName) == "" || strings.TrimSpace(c.City) == "" {
		return errors.New("amap needs hotelName and city")
	}
	if !ValidLocation(c.Location) {
		return errors.New("amap location must be longitude,latitude in GCJ-02")
	}
	if c.KeySecret == "" || strings.Trim(c.KeySecret, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") != "" {
		return errors.New("amap keySecret must be an uppercase secret name")
	}
	if c.TimeoutMs != 0 && (c.TimeoutMs < 500 || c.TimeoutMs > 15000) {
		return errors.New("amap timeoutMs must be between 500 and 15000")
	}
	return nil
}

func ValidLocation(value string) bool {
	parts := strings.Split(value, ",")
	if len(parts) != 2 {
		return false
	}
	for i, part := range parts {
		n, err := strconv.ParseFloat(part, 64)
		bound := 180.0
		if i == 1 {
			bound = 90
		}
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || math.Abs(n) > bound {
			return false
		}
	}
	return true
}

type Query struct {
	City               string      `json:"city,omitempty"`
	OriginCity         string      `json:"originCity,omitempty"`
	DestinationCity    string      `json:"destinationCity,omitempty"`
	SearchScope        SearchScope `json:"searchScope,omitempty"`
	IsDetailed         bool        `json:"isDetailed,omitempty"`
	Action             string      `json:"action"`
	Keyword            string      `json:"keyword,omitempty"`
	Category           string      `json:"category,omitempty"`
	Origin             string      `json:"origin,omitempty"`
	Destination        string      `json:"destination,omitempty"`
	Mode               string      `json:"mode,omitempty"`
	TransitPreference  string      `json:"transitPreference,omitempty"`
	RoutePreference    string      `json:"routePreference,omitempty"`
	ReusePreviousRoute bool        `json:"reusePreviousRoute,omitempty"`
}

type Place struct {
	ID             string `json:"id,omitempty"`
	Ref            string `json:"ref,omitempty"`
	Name           string `json:"name"`
	Address        string `json:"address,omitempty"`
	City           string `json:"city,omitempty"`
	District       string `json:"district,omitempty"`
	IsApproximate  bool   `json:"isApproximate,omitempty"`
	Location       string `json:"location,omitempty"`
	DistanceMeters int    `json:"distanceMeters,omitempty"`
	Category       string `json:"category,omitempty"`
	Phone          string `json:"phone,omitempty"`
	cityCode       string
}

type Step struct {
	Kind           string `json:"kind"`
	TransportMode  string `json:"transportMode,omitempty"`
	Line           string `json:"line,omitempty"`
	Direction      string `json:"direction,omitempty"`
	BoardAt        string `json:"boardAt,omitempty"`
	AlightAt       string `json:"alightAt,omitempty"`
	StopCount      int    `json:"stopCount,omitempty"`
	Entrance       string `json:"entrance,omitempty"`
	Exit           string `json:"exit,omitempty"`
	DistanceMeters int    `json:"distanceMeters,omitempty"`
	Instruction    string `json:"instruction,omitempty"`
}

type Route struct {
	DistanceMeters int    `json:"distanceMeters,omitempty"`
	DurationSec    int    `json:"durationSec,omitempty"`
	WalkingMeters  int    `json:"walkingMeters,omitempty"`
	FareYuan       string `json:"fareYuan,omitempty"`
	Steps          []Step `json:"steps,omitempty"`
	HasMoreSteps   bool   `json:"hasMoreSteps,omitempty"`
}

type Answer struct {
	Source            string     `json:"source"`
	QueriedAt         string     `json:"queriedAt"`
	Status            string     `json:"status"`
	Stage             QueryStage `json:"stage"`
	NextAction        NextAction `json:"nextAction"`
	IsCrossCity       bool       `json:"isCrossCity,omitempty"`
	Message           string     `json:"message,omitempty"`
	ErrorCode         string     `json:"errorCode,omitempty"`
	Mode              string     `json:"mode,omitempty"`
	TransitPreference string     `json:"transitPreference,omitempty"`
	RoutePreference   string     `json:"routePreference,omitempty"`
	Query             *Query     `json:"query,omitempty"`
	CandidateCount    int        `json:"candidateCount,omitempty"`
	MatchedRouteCount int        `json:"matchedRouteCount,omitempty"`
	Strategy          string     `json:"strategy,omitempty"`
	DistanceType      string     `json:"distanceType,omitempty"`
	ClarifyField      string     `json:"clarifyField,omitempty"`
	Origin            *Place     `json:"origin,omitempty"`
	Destination       *Place     `json:"destination,omitempty"`
	Places            []Place    `json:"places,omitempty"`
	Routes            []Route    `json:"routes,omitempty"`
}

// Client uses the caller's policy-controlled transport. base is only replaced
// by the flow simulator or tests, never by tool arguments.
type Client struct {
	HTTP *http.Client
	Base string
	Key  string
}

func (c Client) Query(ctx context.Context, cfg Config, q Query) (a Answer) {
	a = Answer{Source: "AMAP", QueriedAt: time.Now().UTC().Format(time.RFC3339), Status: "INVALID_ARGUMENT", Stage: QueryStageValidation}
	defer func() { a.finish(q) }()
	q = normalizeQuery(q)
	if problem := validateQuery(q); problem != "" {
		a.ErrorCode = "INVALID_QUERY"
		a.Message = problem + " No map lookup ran. Correct conflicting arguments using the caller's known request; ask only if their request is ambiguous."
		return a
	}
	a.Query = &q
	a.Mode, a.TransitPreference, a.RoutePreference = q.Mode, q.TransitPreference, q.RoutePreference
	q.Keyword = strings.TrimSpace(q.Keyword)
	q.Origin = strings.TrimSpace(q.Origin)
	q.Destination = strings.TrimSpace(q.Destination)
	if cfg.Validate() != nil {
		a.Message = "Map configuration is invalid."
		return a
	}
	if len(q.Keyword) > 256 || len(q.Origin) > 256 || len(q.Destination) > 256 || len(q.City) > 80 || len(q.OriginCity) > 80 || len(q.DestinationCity) > 80 {
		a.Message = "Use shorter place names."
		return a
	}
	if q.SearchScope != "" && q.SearchScope != SearchScopeHotelCity && q.SearchScope != SearchScopeNationwide {
		a.Message = "Unknown search scope."
		return a
	}
	if c.Key == "" {
		a.Status = "UNAVAILABLE"
		a.Message = "Map credential is not configured."
		return a
	}
	ms := cfg.TimeoutMs
	if ms == 0 {
		ms = 10000
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(ms)*time.Millisecond)
	defer cancel()
	var err error
	switch q.Action {
	case "NEARBY", "PLACE":
		if strings.TrimSpace(q.Keyword) == "" && q.Category == "" {
			a.Message = "A search keyword or category is required."
			return a
		}
		var types string
		switch q.Category {
		case "", "ALL":
		case "ATTRACTION":
			types = "110000"
		case "ENTERTAINMENT":
			types = "080000"
		case "FOOD":
			types = "050000"
		case "SHOPPING":
			types = "060000"
		case "PHARMACY":
			types = "090600"
		case "HOSPITAL":
			types = "090100"
		case "SUBWAY":
			types = "150500"
		case "BUS_STOP":
			types = "150700"
		case "RAILWAY_STATION":
			types = "150200"
		case "AIRPORT":
			types = "150100"
		case "PARKING":
			types = "150900"
		default:
			a.Message = "Unknown place category."
			return a
		}
		params := url.Values{"keywords": {q.Keyword}, "types": {types}, "offset": {"5"}, "page": {"1"}, "extensions": {"base"}}
		path := "/v3/place/text"
		if q.Action == "NEARBY" {
			path = "/v3/place/around"
			anchor := q.Origin
			if anchor == "" {
				anchor = "HOTEL"
			}
			var places []Place
			a.Stage = QueryStagePlaceResolution
			places, err = c.resolve(ctx, cfg, anchor, q.OriginCity, q.SearchScope)
			if err != nil {
				break
			}
			if len(places) != 1 {
				a.Status = "NEEDS_CLARIFICATION"
				if len(places) == 0 {
					a.Status = "NO_RESULT"
				}
				a.ClarifyField = "origin"
				a.Places = places
				return a
			}
			a.Origin = &places[0]
			params.Set("location", places[0].Location)
			params.Set("radius", "2000")
			params.Set("sortrule", "distance")
			a.DistanceType = "STRAIGHT_LINE"
		} else {
			setSearchCity(params, cfg.City, q.City, q.SearchScope)
		}
		a.Stage = QueryStagePlaceSearch
		var doc map[string]any
		doc, err = c.get(ctx, path, params)
		if err == nil {
			a.Places, err = readPlaces(doc, 5)
			a.Status = "OK"
			if len(a.Places) == 0 {
				a.Status = "NO_RESULT"
			}
		}
	case "ROUTE":
		if q.Mode == "" {
			q.Mode = "TRANSIT"
		}
		a.Mode = q.Mode
		if q.Mode != "TRANSIT" && q.Mode != "DRIVING" && q.Mode != "WALKING" {
			a.Message = "Unknown travel mode."
			return a
		}
		if q.Origin == "" {
			q.Origin = "HOTEL"
		}
		if strings.TrimSpace(q.Destination) == "" {
			a.Message = "Destination is required."
			return a
		}
		for _, endpoint := range []struct {
			field, name, city string
			target            **Place
		}{{"origin", q.Origin, q.OriginCity, &a.Origin}, {"destination", q.Destination, q.DestinationCity, &a.Destination}} {
			var candidates []Place
			a.Stage = QueryStagePlaceResolution
			candidates, err = c.resolve(ctx, cfg, endpoint.name, endpoint.city, q.SearchScope)
			if err != nil {
				break
			}
			if len(candidates) != 1 {
				a.ClarifyField = endpoint.field
				a.Places = candidates
				a.Status = "NEEDS_CLARIFICATION"
				if len(candidates) == 0 {
					a.Status = "NO_RESULT"
				}
				return a
			}
			*endpoint.target = &candidates[0]
		}
		if err != nil {
			break
		}
		a.Stage = QueryStageRoutePlanning
		a.IsCrossCity = a.Origin.cityCode != "" && a.Destination.cityCode != "" && a.Origin.cityCode != a.Destination.cityCode && a.Origin.City != a.Destination.City
		params := url.Values{"origin": {a.Origin.Location}, "destination": {a.Destination.Location}, "extensions": {"base"}}
		path := "/v3/direction/" + strings.ToLower(q.Mode)
		if q.Mode == "TRANSIT" {
			path += "/integrated"
			params.Set("city", a.Origin.cityCode)
			params.Set("cityd", a.Destination.cityCode)
			a.Strategy = transitStrategy(q)
			params.Set("strategy", a.Strategy)
			loc, _ := time.LoadLocation("Asia/Shanghai")
			now := time.Now().In(loc)
			params.Set("date", now.Format("2006-01-02"))
			params.Set("time", now.Format("15:04"))
		}
		var doc map[string]any
		doc, err = c.get(ctx, path, params)
		if err == nil {
			a.Routes, err = readRoutes(doc, q)
			a.CandidateCount = len(a.Routes)
			a.Routes = selectRoutes(a.Routes, q)
			a.MatchedRouteCount = len(a.Routes)
			a.Status = "OK"
			a.DistanceType = "ROUTE"
			if len(a.Routes) == 0 {
				a.Status = "NO_RESULT"
			}
		}
	default:
		a.Message = "Unknown map action."
		return a
	}
	if err != nil {
		a.Status = "UNAVAILABLE"
		a.ErrorCode = "INVALID_RESPONSE"
		var failure lookupFailure
		if errors.As(err, &failure) {
			a.ErrorCode = string(failure)
		}
		a.Message = "Map lookup failed or timed out. Do not infer a route or retry automatically."
	}
	return a
}

func (c Client) get(ctx context.Context, path string, params url.Values) (map[string]any, error) {
	base := c.Base
	if base == "" {
		base = BaseURL
	}
	params.Set("key", c.Key)
	params.Set("output", "JSON")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+path+"?"+params.Encode(), nil)
	if err != nil {
		return nil, errors.New("invalid map request")
	}
	response, err := c.HTTP.Do(req)
	if err != nil {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return nil, lookupFailure("TIMEOUT")
		case errors.Is(ctx.Err(), context.Canceled):
			return nil, lookupFailure("CANCELED")
		}
		if _, refused := egress.IsRefusal(err); refused {
			return nil, lookupFailure("EGRESS_DENIED")
		}
		return nil, lookupFailure("TRANSPORT_ERROR")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, lookupFailure("HTTP_" + strconv.Itoa(response.StatusCode))
	}
	payload, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(payload) > 1<<20 {
		return nil, errors.New("invalid map response size")
	}
	var doc map[string]any
	if json.Unmarshal(payload, &doc) != nil {
		return nil, lookupFailure("INVALID_RESPONSE")
	}
	if text(doc["status"]) != "1" {
		code := text(doc["infocode"])
		if len(code) == 5 && strings.Trim(code, "0123456789") == "" {
			return nil, lookupFailure("PROVIDER_" + code)
		}
		return nil, lookupFailure("PROVIDER_ERROR")
	}
	return doc, nil
}

func readPlaces(doc map[string]any, limit int) ([]Place, error) {
	rows, ok := doc["pois"].([]any)
	if !ok {
		return nil, errors.New("missing map places")
	}
	var places []Place
	seen := map[string]bool{}
	for _, row := range rows {
		p := object(row)
		name, location := text(p["name"]), text(p["location"])
		if name == "" || !ValidLocation(location) {
			continue
		}
		id := text(p["id"])
		identity := id
		if identity == "" {
			identity = name + location
		}
		if seen[identity] {
			continue
		}
		seen[identity] = true
		city := text(p["cityname"])
		code := text(p["citycode"])
		if code == "" {
			code = city
		}
		places = append(places, Place{ID: id, Ref: placeRef(id), Name: name, Address: text(p["address"]), District: text(p["adname"]), Location: location, City: city, Category: text(p["type"]), Phone: text(p["tel"]), DistanceMeters: number(p["distance"]), cityCode: code})
		if len(places) == limit {
			break
		}
	}
	return places, nil
}

func object(v any) map[string]any { m, _ := v.(map[string]any); return m }
func array(v any) []any           { a, _ := v.([]any); return a }
func text(v any) string {
	var s string
	switch x := v.(type) {
	case string:
		s = x
	case float64:
		s = strconv.FormatFloat(x, 'f', -1, 64)
	}
	if utf8.RuneCountInString(s) > 180 {
		s = string([]rune(s)[:180])
	}
	return s
}
func number(v any) int {
	n, _ := strconv.ParseFloat(text(v), 64)
	if n < 0 || n > 1e9 {
		return 0
	}
	return int(n)
}

// lookupFailure carries only a bounded diagnostic code, never an upstream
// message or URL: AMap credentials travel in a query string.
type lookupFailure string

func (f lookupFailure) Error() string { return string(f) }
