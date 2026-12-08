// Package dispatch matches requested trips with drivers: it finds candidates
// in expanding rings, ranks them, reserves one atomically and offers them the
// trip, moving on to the next when they decline or the offer times out.
package dispatch

import (
	"cmp"
	"slices"

	"app/fleet"
	"app/support/geo"
)

// Ranked is a candidate with the numbers dispatch decided on.
type Ranked struct {
	fleet.Candidate
	ETASeconds int     `json:"eta_seconds"`
	Score      float64 `json:"score"`
}

// Score turns a candidate into a cost, lower is better (ADR-006):
//
//	cost = pickup ETA × rating factor × acceptance factor × heading factor
//
// A 5★ driver pays no penalty and every missing star adds 10%; a driver who
// accepts half their offers costs 25% more than one who accepts them all; a
// driver heading away from the pickup (more than 90°) costs 20% more because
// they have to turn around.
func Score(c fleet.Candidate, pickup geo.Point) Ranked {
	eta := geo.ETASeconds(c.Point, pickup)

	rating := 1 + 0.1*max(0, 5-c.Rating)
	acceptance := 1 + 0.5*(1-min(1, max(0, c.AcceptanceRate)))
	heading := 1.0
	if c.DistanceKm > 0.2 && geo.AngleBetween(c.Heading, geo.Bearing(c.Point, pickup)) > 90 {
		heading = 1.2
	}

	return Ranked{
		Candidate:  c,
		ETASeconds: eta,
		Score:      float64(max(eta, 30)) * rating * acceptance * heading,
	}
}

// Rank scores candidates, drops excluded drivers and sorts the rest best first.
func Rank(candidates []fleet.Candidate, pickup geo.Point, excluded map[int64]bool) []Ranked {
	ranked := make([]Ranked, 0, len(candidates))
	for _, c := range candidates {
		if !excluded[c.DriverID] {
			ranked = append(ranked, Score(c, pickup))
		}
	}

	slices.SortStableFunc(ranked, func(a, b Ranked) int {
		return cmp.Or(cmp.Compare(a.Score, b.Score), cmp.Compare(a.DriverID, b.DriverID))
	})

	return ranked
}
