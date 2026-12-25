// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/rasonyang/ai-native-callcenter/internal/amap"
)

type mapRouteContext struct {
	query amap.Query
}

// Reuse is explicit: an unrelated new route never inherits a prior endpoint
// or restriction. No state lives in Backend, which is shared across calls.
func (r *Runtime) runAMap(ctx context.Context, tool Tool, args map[string]any) (Result, error) {
	var q amap.Query
	payload, err := json.Marshal(args)
	if err != nil || json.Unmarshal(payload, &q) != nil {
		return Failed("Invalid map query arguments.", "Correct the query arguments; no map lookup ran."), nil
	}
	if q.ReusePreviousRoute && strings.EqualFold(strings.TrimSpace(q.Action), "ROUTE") {
		previous, ok := r.mapRoutes[tool.Name()]
		if ok {
			q = reuseMapRoute(previous.query, q)
			r.log.Info("map route context reused", "tool", tool.Name())
		}
	}
	payload, _ = json.Marshal(q)
	var effective map[string]any
	_ = json.Unmarshal(payload, &effective)
	result, err := r.backend.Call(ctx, r.log, tool, effective, r.engine.Slots())
	if err != nil {
		return result, err
	}
	a, ok := result.ModelOnly["map"].(amap.Answer)
	if ok && a.Stage == amap.QueryStageRoutePlanning && a.Query != nil && a.Origin != nil && a.Destination != nil &&
		(a.Status == "OK" || a.Status == "NO_RESULT") {
		previous := *a.Query
		previous.Origin, previous.Destination = mapEndpoint(a.Origin, previous.Origin), mapEndpoint(a.Destination, previous.Destination)
		previous.ReusePreviousRoute, previous.IsDetailed = false, false
		if r.mapRoutes == nil {
			r.mapRoutes = make(map[string]mapRouteContext)
		}
		r.mapRoutes[tool.Name()] = mapRouteContext{query: previous}
	}
	return result, nil
}

func mapEndpoint(place *amap.Place, original string) string {
	if place.Ref != "" {
		return place.Ref
	}
	if place.IsApproximate && original != "" {
		return original
	}
	return place.Name
}

func reuseMapRoute(previous, q amap.Query) amap.Query {
	q.ReusePreviousRoute = false
	if strings.TrimSpace(q.Origin) == "" {
		q.Origin = previous.Origin
		if q.OriginCity == "" {
			q.OriginCity = previous.OriginCity
		}
	}
	if strings.TrimSpace(q.Destination) == "" {
		q.Destination = previous.Destination
		if q.DestinationCity == "" {
			q.DestinationCity = previous.DestinationCity
		}
	}
	if q.SearchScope == "" {
		q.SearchScope = previous.SearchScope
	}
	if q.Mode == "" {
		q.Mode = previous.Mode
	}
	if strings.EqualFold(strings.TrimSpace(q.Mode), "TRANSIT") {
		if q.TransitPreference == "" {
			q.TransitPreference = previous.TransitPreference
		}
		if q.RoutePreference == "" {
			q.RoutePreference = previous.RoutePreference
		}
	}
	return q
}

func mapTransportModes(route amap.Route) []string {
	var modes []string
	for _, step := range route.Steps {
		if step.TransportMode != "" && !slices.Contains(modes, step.TransportMode) {
			modes = append(modes, step.TransportMode)
		}
	}
	return modes
}
