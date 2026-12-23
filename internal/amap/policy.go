// SPDX-License-Identifier: Apache-2.0

package amap

import (
	"cmp"
	"slices"
	"strings"
)

func normalizeQuery(q Query) Query {
	q.Action = strings.ToUpper(strings.TrimSpace(q.Action))
	q.Mode = strings.ToUpper(strings.TrimSpace(q.Mode))
	q.Category = strings.ToUpper(strings.TrimSpace(q.Category))
	q.TransitPreference = strings.ToUpper(strings.TrimSpace(q.TransitPreference))
	q.RoutePreference = strings.ToUpper(strings.TrimSpace(q.RoutePreference))
	q.Origin, q.Destination = strings.TrimSpace(q.Origin), strings.TrimSpace(q.Destination)
	if q.Action == "ROUTE" && q.Mode == "" {
		q.Mode = "TRANSIT"
	}
	return q
}

// Check combinations before any lookup. An invalid tool argument is not a
// missing place or an unsupported journey, and must not trigger another mode.
func validateQuery(q Query) string {
	if !slices.Contains([]string{"NEARBY", "PLACE", "ROUTE"}, q.Action) {
		return "Unknown map action."
	}
	if q.ReusePreviousRoute {
		return "There is no resolved previous route in this call; supply its endpoints."
	}
	if !slices.Contains([]string{"", "ANY", "BUS_ONLY", "SUBWAY_ONLY"}, q.TransitPreference) {
		return "Unknown transitPreference."
	}
	if !slices.Contains([]string{"", "FASTEST", "LESS_WALKING", "FEWER_TRANSFERS"}, q.RoutePreference) {
		return "Unknown routePreference."
	}
	if q.Action == "ROUTE" {
		if !slices.Contains([]string{"TRANSIT", "DRIVING", "WALKING"}, q.Mode) {
			return "Unknown travel mode."
		}
		if q.Category != "" {
			return "A route uses endpoints, not a nearby category."
		}
		if q.Destination == "" {
			return "A route destination is required."
		}
		if q.Mode != "TRANSIT" && ((q.TransitPreference != "" && q.TransitPreference != "ANY") || (q.RoutePreference != "" && q.RoutePreference != "FASTEST")) {
			return "Transit constraints apply only to TRANSIT, not driving or walking."
		}
		return ""
	}
	if q.Mode != "" || q.TransitPreference != "" || q.RoutePreference != "" {
		return "Place searches use a keyword/category and optional centre, not route parameters."
	}
	if !slices.Contains([]string{"", "ALL", "ATTRACTION", "ENTERTAINMENT", "FOOD", "SHOPPING", "PHARMACY", "HOSPITAL", "SUBWAY", "BUS_STOP", "RAILWAY_STATION", "AIRPORT", "PARKING"}, q.Category) {
		return "Unknown place category."
	}
	// Only unambiguous category names are checked; general place names are
	// resolved by the provider rather than guessed from incidental words.
	keyword := strings.ToLower(strings.TrimSpace(q.Keyword))
	for category, terms := range map[string][]string{
		"BUS_STOP":        {"公交站", "公交车站", "bus stop"},
		"SUBWAY":          {"地铁站", "轨道交通站", "subway station", "metro station"},
		"RAILWAY_STATION": {"火车站", "高铁站", "railway station"},
		"AIRPORT":         {"机场", "airport"},
		"PARKING":         {"停车场", "parking lot"},
	} {
		if slices.Contains(terms, keyword) && q.Category != "" && q.Category != "ALL" && q.Category != category {
			return "The keyword and category conflict; use the matching category or ALL."
		}
	}
	return ""
}

func transitStrategy(q Query) string {
	// AMap v3: 0 fastest, 2 fewest transfers, 3 least walking, 5 no subway.
	// Hard constraints take precedence; soft preferences sort their matches.
	if q.TransitPreference == "BUS_ONLY" {
		return "5"
	}
	switch q.RoutePreference {
	case "LESS_WALKING":
		return "3"
	case "FEWER_TRANSFERS":
		return "2"
	default:
		return "0"
	}
}

func transitMode(kind, name string) string {
	kind = strings.ToLower(kind)
	if strings.Contains(kind, "地铁") || strings.Contains(kind, "轻轨") || strings.Contains(kind, "subway") {
		return "SUBWAY"
	}
	if strings.Contains(kind, "公交") || strings.Contains(kind, "巴士") || strings.Contains(kind, "专线") || strings.Contains(kind, "bus") {
		return "BUS"
	}
	if kind != "" {
		return "UNKNOWN"
	}
	// Older provider responses omit type. Recognise only explicit line forms;
	// unknown modes can be reported generally but cannot satisfy a strict filter.
	name = strings.ToLower(name)
	if strings.Contains(name, "轨道交通") || strings.Contains(name, "地铁") || strings.Contains(name, "subway") || strings.Contains(name, "metro") {
		return "SUBWAY"
	}
	line := strings.Split(name, "(")[0]
	if strings.HasSuffix(line, "路") || strings.Contains(line, "公交") || strings.Contains(line, "巴士") {
		return "BUS"
	}
	return "UNKNOWN"
}

func selectRoutes(routes []Route, q Query) []Route {
	var selected []Route
	for _, route := range routes {
		matches, transitCount := true, 0
		for _, step := range route.Steps {
			if step.Kind != "TRANSIT" {
				continue
			}
			transitCount++
			if (q.TransitPreference == "BUS_ONLY" && step.TransportMode != "BUS") ||
				(q.TransitPreference == "SUBWAY_ONLY" && step.TransportMode != "SUBWAY") {
				matches = false
			}
		}
		if q.Mode == "TRANSIT" && transitCount == 0 {
			matches = false
		}
		if matches {
			selected = append(selected, route)
		}
	}
	// Preserve provider order when no preference was requested. The provider's
	// ranking is not necessarily duration alone (waiting and service matter).
	if q.RoutePreference != "" {
		slices.SortStableFunc(selected, func(a, b Route) int {
			var order int
			switch q.RoutePreference {
			case "LESS_WALKING":
				order = cmp.Compare(a.WalkingMeters, b.WalkingMeters)
			case "FEWER_TRANSFERS":
				order = cmp.Compare(transfers(a), transfers(b))
			}
			if order == 0 {
				order = cmp.Compare(a.DurationSec, b.DurationSec)
			}
			return order
		})
	}
	return selected
}

func transfers(r Route) int {
	count := 0
	for _, step := range r.Steps {
		if step.Kind == "TRANSIT" {
			count++
		}
	}
	return max(0, count-1)
}
