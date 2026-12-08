package models

import "testing"

func TestTripStateMachine(t *testing.T) {
	legal := []struct{ from, to TripStatus }{
		{TripRequested, TripMatching},
		{TripRequested, TripCancelled},
		{TripMatching, TripDriverAssigned},
		{TripMatching, TripCancelled},
		{TripDriverAssigned, TripDriverArrived},
		{TripDriverAssigned, TripMatching},
		{TripDriverAssigned, TripCancelled},
		{TripDriverArrived, TripInProgress},
		{TripDriverArrived, TripMatching},
		{TripDriverArrived, TripCancelled},
		{TripInProgress, TripCompleted},
	}
	for _, c := range legal {
		if !c.from.CanBecome(c.to) {
			t.Errorf("%s → %s should be allowed", c.from, c.to)
		}
	}

	illegal := []struct{ from, to TripStatus }{
		{TripRequested, TripDriverAssigned},
		{TripMatching, TripInProgress},
		{TripInProgress, TripCancelled},
		{TripCompleted, TripCancelled},
		{TripCancelled, TripMatching},
		{TripDriverArrived, TripCompleted},
	}
	for _, c := range illegal {
		if c.from.CanBecome(c.to) {
			t.Errorf("%s → %s should be refused", c.from, c.to)
		}
	}
}
