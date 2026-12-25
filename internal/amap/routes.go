// SPDX-License-Identifier: Apache-2.0

package amap

import (
	"errors"
	"strings"
)

func readRoutes(doc map[string]any, q Query) ([]Route, error) {
	mode := q.Mode
	route := object(doc["route"])
	key := "paths"
	if mode == "TRANSIT" {
		key = "transits"
	}
	rows, ok := route[key].([]any)
	if !ok {
		return nil, errors.New("missing map routes")
	}
	var routes []Route
	for _, row := range rows {
		p := object(row)
		r := Route{DistanceMeters: number(p["distance"]), DurationSec: number(p["duration"])}
		if mode == "TRANSIT" {
			r.FareYuan = text(p["cost"])
			r.WalkingMeters = number(p["walking_distance"])
			isComplete := true
			for _, segment := range array(p["segments"]) {
				s := object(segment)
				// Do not turn a railway/taxi itinerary into an incomplete bus route.
				if text(object(s["railway"])["id"]) != "" || text(object(s["railway"])["name"]) != "" || number(object(s["taxi"])["distance"]) > 0 {
					isComplete = false
					break
				}
				walk := object(s["walking"])
				if number(walk["distance"]) > 0 {
					r.Steps = append(r.Steps, Step{Kind: "WALK", DistanceMeters: number(walk["distance"])})
				}
				lines := array(object(s["bus"])["buslines"])
				if len(lines) > 0 {
					line := object(lines[0])
					for _, candidate := range lines {
						candidate := object(candidate)
						kind := transitMode(text(candidate["type"]), text(candidate["name"]))
						if (q.TransitPreference == "BUS_ONLY" && kind == "BUS") || (q.TransitPreference == "SUBWAY_ONLY" && kind == "SUBWAY") {
							line = candidate
							break
						}
					}
					step := Step{Kind: "TRANSIT", TransportMode: transitMode(text(line["type"]), text(line["name"])), Line: text(line["name"]), Direction: text(line["final_station"]), BoardAt: text(object(line["departure_stop"])["name"]), AlightAt: text(object(line["arrival_stop"])["name"]), StopCount: number(line["via_num"]) + 1, Entrance: text(object(s["entrance"])["name"]), Exit: text(object(s["exit"])["name"])}
					if step.Direction == "" {
						step.Direction = lineDirection(step.Line)
					}
					if step.Line == "" || step.BoardAt == "" || step.AlightAt == "" {
						isComplete = false
						break
					}
					r.Steps = append(r.Steps, step)
				}
			}
			if !isComplete || len(r.Steps) > 16 {
				continue
			}
		} else {
			for _, raw := range array(p["steps"]) {
				step := object(raw)
				instruction := text(step["instruction"])
				if instruction == "" {
					continue
				}
				if len(r.Steps) == 10 {
					r.HasMoreSteps = true
					break
				}
				kind := "DRIVE"
				if mode == "WALKING" {
					kind = "WALK"
				}
				r.Steps = append(r.Steps, Step{Kind: kind, Instruction: instruction, DistanceMeters: number(step["distance"])})
			}
		}
		if len(r.Steps) == 0 || r.DistanceMeters == 0 || r.DurationSec == 0 {
			continue
		}
		routes = append(routes, r)
	}
	return routes, nil
}

func lineDirection(line string) string {
	line = strings.TrimSpace(line)
	if !strings.HasSuffix(line, ")") && !strings.HasSuffix(line, "）") {
		return ""
	}
	for _, separator := range []string{"--", "→"} {
		if i := strings.LastIndex(line, separator); i >= 0 {
			return strings.TrimSpace(strings.TrimRight(line[i+len(separator):], ")）"))
		}
	}
	return ""
}
