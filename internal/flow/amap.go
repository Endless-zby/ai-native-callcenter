// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/amap"
)

func (b *Backend) callAMap(ctx context.Context, log *slog.Logger, tool Tool, args map[string]any) (Result, error) {
	if log == nil {
		log = b.log
	}
	if tool.AMap == nil {
		return Failed("Map configuration is missing.", ""), nil
	}
	var query amap.Query
	payload, err := json.Marshal(args)
	if err != nil || json.Unmarshal(payload, &query) != nil {
		return Failed("Invalid map query arguments.", ""), nil
	}
	key, _ := b.secrets(SecretEnv(tool.AMap.KeySecret))
	client := amap.Client{HTTP: b.client, Key: key}
	if b.isBasePinned && b.base != nil {
		client.Base = b.base.String()
	}
	started := time.Now()
	answer := client.Query(ctx, *tool.AMap, query)
	attrs := []any{
		"event", "MAP_QUERY_COMPLETED", "tool", tool.Name(), "action", query.Action, "mode", answer.Mode,
		"searchScope", query.SearchScope, "queryCity", query.City, "originCity", query.OriginCity, "destinationCity", query.DestinationCity,
		"stage", answer.Stage, "status", answer.Status, "nextAction", answer.NextAction, "errorCode", answer.ErrorCode,
		"placeCount", len(answer.Places), "routeCount", len(answer.Routes), "isCrossCity", answer.IsCrossCity,
		"elapsedMs", time.Since(started).Milliseconds(),
		"transitPreference", answer.TransitPreference, "routePreference", answer.RoutePreference,
		"strategy", answer.Strategy, "candidateCount", answer.CandidateCount, "matchedRouteCount", answer.MatchedRouteCount,
	}
	if answer.Origin != nil {
		attrs = append(attrs, "originName", answer.Origin.Name, "originRef", answer.Origin.Ref)
	}
	if answer.Destination != nil {
		attrs = append(attrs, "destinationName", answer.Destination.Name, "destinationRef", answer.Destination.Ref)
	}
	if len(answer.Routes) > 0 {
		r := answer.Routes[0]
		attrs = append(attrs, "distanceMeters", r.DistanceMeters, "durationSec", r.DurationSec, "walkingMeters", r.WalkingMeters, "fareYuan", r.FareYuan, "transportModes", mapTransportModes(r))
	}
	log.Info("map tool completed", attrs...)
	hint := "Follow map.status, stage and nextAction, not the tool's ok flag. Never supply unreturned routes, times or fares. An unresolved request needs its next step, not a generic closing question. " + answer.Message
	return Result{IsOK: answer.Status != "UNAVAILABLE" && answer.Status != "INVALID_ARGUMENT", Fields: map[string]any{"status": answer.Status}, ModelOnly: map[string]any{"map": answer}, Hint: hint}, nil
}
