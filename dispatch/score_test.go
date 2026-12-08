package dispatch

import (
	"testing"

	"app/fleet"
	"app/support/geo"
)

var pickup = geo.Point{Lat: 21.0285, Lng: 105.8542}

func TestNearerDriversRankFirst(t *testing.T) {
	near := candidate(1, 21.0295, 105.8542)
	far := candidate(2, 21.0400, 105.8542)

	ranked := Rank([]fleet.Candidate{far, near}, pickup, nil)
	if ranked[0].DriverID != 1 {
		t.Fatalf("expected the nearer driver first, got %+v", ranked)
	}
}

func TestExcludedDriversAreSkipped(t *testing.T) {
	ranked := Rank([]fleet.Candidate{candidate(1, 21.03, 105.85), candidate(2, 21.03, 105.86)}, pickup, map[int64]bool{1: true})
	if len(ranked) != 1 || ranked[0].DriverID != 2 {
		t.Fatalf("expected only driver 2, got %+v", ranked)
	}
}

func TestPenaltiesForRatingAcceptanceAndHeading(t *testing.T) {
	base := candidate(1, 21.0385, 105.8542)
	base.Heading = 180 // driving south, towards the pickup

	lowRated := base
	lowRated.Rating = 4.0
	picky := base
	picky.AcceptanceRate = 0.5
	away := base
	away.Heading = 0

	b := Score(base, pickup).Score
	if got := Score(lowRated, pickup).Score; got <= b {
		t.Errorf("a 4★ driver should cost more than a 5★ one: %v vs %v", got, b)
	}
	if got := Score(picky, pickup).Score; got <= b {
		t.Errorf("a driver accepting half their offers should cost more: %v vs %v", got, b)
	}
	if got := Score(away, pickup).Score; got <= b {
		t.Errorf("a driver heading away should cost more: %v vs %v", got, b)
	}
}

func candidate(id int64, lat, lng float64) fleet.Candidate {
	p := geo.Point{Lat: lat, Lng: lng}

	return fleet.Candidate{
		DriverID:       id,
		Point:          p,
		DistanceKm:     geo.DistanceKm(p, pickup),
		Heading:        geo.Bearing(p, pickup),
		Rating:         5,
		AcceptanceRate: 1,
	}
}
