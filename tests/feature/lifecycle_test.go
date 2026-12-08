package feature_test

import (
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/queuetest"

	"app/dispatch"
	"app/fleet"
	"app/models"
	"app/tests"
)

// assigned books a trip and has the nearest driver accept it.
func assigned(t *testing.T, client *laraveltest.Client) (models.Trip, models.Driver, *laraveltest.Client, *laraveltest.Client) {
	t.Helper()
	driver, driverApp := tests.OnlineDriver(t, client, near(100))
	trip, rider := book(t, client)
	offer := pendingOffer(t, client, trip.ID)

	driverApp.PostJSON("/api/v1/driver/offers/"+itoa(offer.ID)+"/acceptance", nil).AssertOK()

	return trip, driver, driverApp, rider
}

func TestADriverTakesATripFromPickupToCompletion(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client, queuetest.Only(dispatch.ExpireOffer{}))
	trip, driver, driverApp, _ := assigned(t, client)
	path := "/api/v1/driver/trips/" + itoa(trip.ID)

	driverApp.PostJSON(path+"/start", nil).AssertConflict()
	driverApp.PostJSON(path+"/arrival", nil).AssertOK().AssertJSONPath("status", "driver_arrived")
	driverApp.PostJSON(path+"/start", nil).AssertOK().AssertJSONPath("status", "in_progress")
	driverApp.PostJSON(path+"/completion", nil).
		AssertOK().
		AssertJSONPath("status", "completed").
		AssertJSONPath("hold_status", "captured")

	if got := status(t, client, driver.ID); got != fleet.Available {
		t.Fatalf("driver is %s after completing, want available", got)
	}
	client.AssertDatabaseCount("trip_events", 6) // requested, matching, assigned, arrived, in_progress, completed
}

func TestOnlyTheAssignedDriverMovesTheTrip(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client, queuetest.Only(dispatch.ExpireOffer{}))
	trip, _, _, _ := assigned(t, client)
	_, other := tests.Driver(t, client)

	other.PostJSON("/api/v1/driver/trips/"+itoa(trip.ID)+"/arrival", nil).AssertNotFound()
}

func TestCancellingEarlyIsFreeAndLateCostsAFee(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client, queuetest.Only(dispatch.ExpireOffer{}))
	trip, driver, _, rider := assigned(t, client)

	client.Travel(3 * time.Minute)
	rider.PostJSON("/api/v1/trips/"+itoa(trip.ID)+"/cancellation", map[string]any{"reason": "changed plans"}).
		AssertOK().
		AssertJSONPath("status", "cancelled").
		AssertJSONPath("cancellation_fee", float64(20000)).
		AssertJSONPath("hold_status", "captured")

	if got := status(t, client, driver.ID); got != fleet.Available {
		t.Fatalf("driver is %s after the rider cancelled, want available", got)
	}
}

func TestCancellingWhileMatchingFreesTheReservedDriver(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client, queuetest.Only(dispatch.ExpireOffer{}))
	driver, _ := tests.OnlineDriver(t, client, near(100))
	trip, rider := book(t, client)

	rider.PostJSON("/api/v1/trips/"+itoa(trip.ID)+"/cancellation", nil).
		AssertOK().
		AssertJSONPath("cancellation_fee", float64(0)).
		AssertJSONPath("hold_status", "released")

	client.AssertDatabaseHas("trip_offers", map[string]any{"trip_id": trip.ID, "status": "cancelled"})
	if got := status(t, client, driver.ID); got != fleet.Available {
		t.Fatalf("reserved driver is %s, want available", got)
	}
}

func TestADriverHandingBackATripSendsItBackToDispatch(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client, queuetest.Only(dispatch.ExpireOffer{}))
	trip, first, firstApp, _ := assigned(t, client)
	second, _ := tests.OnlineDriver(t, client, near(300))

	firstApp.PostJSON("/api/v1/driver/trips/"+itoa(trip.ID)+"/cancellation", map[string]any{"reason": "flat tyre"}).
		AssertOK().
		AssertJSONPath("status", "matching").
		AssertJSONPath("driver_id", nil)
	relay(t, client)

	if next := pendingOffer(t, client, trip.ID); next.DriverID != second.ID {
		t.Fatalf("trip was re-offered to %d, want %d", next.DriverID, second.ID)
	}
	if got := status(t, client, first.ID); got != fleet.Available {
		t.Fatalf("first driver is %s, want available", got)
	}
}

func TestLocationUpdatesDropStaleAndTooFrequentOnes(t *testing.T) {
	client := tests.New(t)
	_, driverApp := tests.Driver(t, client)
	now := client.Now().UnixMilli()

	driverApp.PostJSON("/api/v1/driver/locations", map[string]any{"lat": 21.03, "lng": 105.85, "ts": now}).AssertOK()
	driverApp.PostJSON("/api/v1/driver/locations", map[string]any{"lat": 21.03, "lng": 105.85, "ts": now - 1000}).AssertTooManyRequests()

	client.Travel(200 * time.Millisecond)
	driverApp.PostJSON("/api/v1/driver/locations", map[string]any{"lat": 21.03, "lng": 105.85, "ts": now + 200}).AssertTooManyRequests()

	client.Travel(time.Second)
	driverApp.PostJSON("/api/v1/driver/locations", map[string]any{"lat": 21.03, "lng": 105.85, "ts": now + 1200}).AssertOK()
	driverApp.PostJSON("/api/v1/driver/locations", map[string]any{"lat": 0, "lng": 0}).AssertUnprocessable()
}

func TestSilentDriversGoOffline(t *testing.T) {
	client := tests.New(t)
	driver, _ := tests.OnlineDriver(t, client, near(100))

	client.Travel(31 * time.Second)
	if _, err := fleet.SweepHeartbeats(client.Context()); err != nil {
		t.Fatal(err)
	}

	if got := status(t, client, driver.ID); got != fleet.Offline {
		t.Fatalf("driver is %s, want offline", got)
	}
	client.WithHeader("X-Internal-Token", "testing-internal").GetJSON("/api/v1/internal/drivers/nearby?lat=21.0285&lng=105.8542").AssertOK().AssertJSONCount("", 0)
}

func TestABusyDriverCannotGoOffline(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client, queuetest.Only(dispatch.ExpireOffer{}))
	_, _, driverApp, _ := assigned(t, client)

	driverApp.PutJSON("/api/v1/driver/availability", map[string]any{"status": "offline"}).
		AssertConflict().
		AssertJSONPath("status", "on_trip")
}

func TestInternalRoutesNeedTheInternalToken(t *testing.T) {
	client := tests.New(t)

	client.GetJSON("/api/v1/internal/surges").AssertStatus(401)
	client.WithHeader("X-Internal-Token", "wrong").GetJSON("/api/v1/internal/surges").AssertStatus(401)
	client.WithHeader("X-Internal-Token", "testing-internal").GetJSON("/api/v1/internal/surges").AssertOK()
}
