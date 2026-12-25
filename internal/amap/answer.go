// SPDX-License-Identifier: Apache-2.0

package amap

type QueryStage string

const (
	QueryStageValidation      QueryStage = "VALIDATION"
	QueryStagePlaceResolution QueryStage = "PLACE_RESOLUTION"
	QueryStagePlaceSearch     QueryStage = "PLACE_SEARCH"
	QueryStageRoutePlanning   QueryStage = "ROUTE_PLANNING"
)

type NextAction string

const (
	NextActionReportResult       NextAction = "REPORT_RESULT"
	NextActionCorrectQuery       NextAction = "CORRECT_QUERY"
	NextActionClarifyPlace       NextAction = "CLARIFY_PLACE"
	NextActionOfferDriving       NextAction = "OFFER_DRIVING"
	NextActionExplainUnavailable NextAction = "EXPLAIN_UNAVAILABLE"
)

// Guidance is derived from the actual stage and status, not from whether the
// HTTP tool completed. No route facts are inferred from a failed lookup.
func (a *Answer) finish(q Query) {
	a.NextAction = NextActionExplainUnavailable
	switch a.Status {
	case "INVALID_ARGUMENT":
		a.NextAction = NextActionCorrectQuery
	case "OK":
		a.NextAction = NextActionReportResult
		if len(a.Routes) > 0 {
			limit := 1
			if q.IsDetailed {
				limit = 2
			}
			if len(a.Routes) > limit {
				a.Routes = a.Routes[:limit]
			}
			if !q.IsDetailed && a.Mode == "DRIVING" {
				a.Routes[0].Steps = nil
			}
			a.Message = "Start with one route. Include necessary walking, direction and transfers for transit; for driving state estimated duration, optionally distance, without turn-by-turn roads. Use only returned facts; no taxi fare estimate. Times and fares are estimates."
			if q.IsDetailed {
				a.Message = "Answer only the requested follow-up detail or alternative using the returned routes. Preserve necessary walking and transfers; never claim truncated steps form complete navigation. Times and fares are estimates."
			}
			if a.Mode == "TRANSIT" {
				a.Message += " Respect transitPreference and routePreference. Say the total duration followed by 'including about X kilometres/metres of walking', using walkingMeters only; walking is part of the trip, not its total distance. Preserve full boarding/alighting stop names, direction and required transfers; do not merge similarly named stops or invent a transfer walk."
			}
			if (a.Origin != nil && a.Origin.IsApproximate) || (a.Destination != nil && a.Destination.IsApproximate) {
				a.Message += " A city-level endpoint is a city-centre reference, not the caller's exact location; disclose this."
			}
		}
	case "NEEDS_CLARIFICATION":
		a.ErrorCode = "AMBIGUOUS_PLACE"
		a.NextAction = NextActionClarifyPlace
		a.Message = "Only the named endpoint is ambiguous; no route was queried. Ask one short location question using the returned candidates and addresses. Reuse the chosen ref (POI:id). Do not claim there is no transit route or invent driving time."
	case "NO_RESULT":
		if a.Stage == QueryStagePlaceResolution || a.Stage == QueryStagePlaceSearch {
			a.ErrorCode = "PLACE_NOT_FOUND"
			a.NextAction = NextActionClarifyPlace
			a.Message = "The place was not found; this is not a no-route result. Ask for the place's full name or city. Do not substitute another place or invent a route or driving duration."
			if a.Stage == QueryStagePlaceSearch {
				a.Message = "This search returned no matching places; it does not prove none exist nearby. Briefly explain this and ask whether to adjust the keyword or area; do not invent places or expand to another city silently."
			}
		} else {
			a.ErrorCode = "NO_SUPPORTED_ROUTE"
			if q.TransitPreference != "" && q.TransitPreference != "ANY" {
				a.ErrorCode = "NO_MATCHING_ROUTE"
			}
			a.Message = "No complete supported route matching the requested mode and constraints was returned. Never relax a transport constraint without consent. Do not state that no transport exists. Do not infer railway, coach, timetables, fares or driving time."
			if a.Mode == "TRANSIT" {
				a.NextAction = NextActionOfferDriving
				a.Message += " Briefly explain the lookup limit and ask whether to check driving instead; query DRIVING only if the caller agrees."
			}
		}
	}
}
