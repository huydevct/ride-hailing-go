package rides

import (
	"testing"
	"time"

	"app/models"
	"app/services"
)

func TestCancellationFee(t *testing.T) {
	cfg := services.Pricing{CancellationFee: 20000, FreeCancelAfterAssign: 2 * time.Minute}
	now := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	justAssigned := now.Add(-time.Minute)
	assignedLongAgo := now.Add(-5 * time.Minute)

	cases := []struct {
		name string
		trip models.Trip
		want int64
	}{
		{"while matching", models.Trip{Status: models.TripMatching}, 0},
		{"within the grace period", models.Trip{Status: models.TripDriverAssigned, AssignedAt: &justAssigned}, 0},
		{"after the grace period", models.Trip{Status: models.TripDriverAssigned, AssignedAt: &assignedLongAgo}, 20000},
		{"once the driver arrived", models.Trip{Status: models.TripDriverArrived, AssignedAt: &justAssigned}, 20000},
	}
	for _, c := range cases {
		if got := CancellationFee(cfg, c.trip, now); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}
