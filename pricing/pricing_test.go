package pricing

import (
	"testing"
	"time"

	"app/services"
)

var cfg = services.Pricing{
	BaseFare: 12000, PerKm: 9000, PerMinute: 500, MinimumFare: 20000,
	SurgeCap: 3, SurgeAlpha: 0.3, SurgeWindow: 5 * time.Minute,
}

func TestFare(t *testing.T) {
	if got := Fare(cfg, 0.5, 1, 1); got != 20000 {
		t.Errorf("short ride: got %d, want the 20,000 minimum", got)
	}
	if got := Fare(cfg, 5, 12, 1); got != 63000 {
		t.Errorf("5 km / 12 min: got %d, want 63,000", got)
	}
	if got := Fare(cfg, 5, 12, 1.5); got != 95000 {
		t.Errorf("with 1.5× surge: got %d, want 95,000 (94,500 rounded up)", got)
	}
}

func TestSurgeStaysAtOneWhenSupplyCoversDemand(t *testing.T) {
	if got := Surge(10, 20, 1, cfg); got != 1 {
		t.Fatalf("got %v, want 1", got)
	}
}

func TestSurgeRisesGraduallyAndIsCapped(t *testing.T) {
	// 300 requests for 10 drivers: raw surge is capped at 3.0, and smoothing
	// climbs towards it over several ticks instead of jumping.
	surge := 1.0
	var steps []float64
	for range 15 {
		surge = Surge(300, 10, surge, cfg)
		steps = append(steps, surge)
	}

	if steps[0] >= 2 {
		t.Errorf("first step jumped to %v; smoothing should move only part of the way", steps[0])
	}
	for i := 1; i < len(steps); i++ {
		if steps[i] < steps[i-1] {
			t.Errorf("surge fell from %v to %v while demand held", steps[i-1], steps[i])
		}
	}
	if last := steps[len(steps)-1]; last > cfg.SurgeCap || last < 2.8 {
		t.Errorf("surge settled at %v, want close to the %v cap", last, cfg.SurgeCap)
	}
}

func TestSurgeDecaysWhenDemandFalls(t *testing.T) {
	if got := Surge(0, 10, 2.5, cfg); got >= 2.5 || got < 1 {
		t.Fatalf("got %v, want between 1 and 2.5", got)
	}
}
