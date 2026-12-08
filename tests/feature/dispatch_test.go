package feature_test

import (
	"sync"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/dispatch"
	"app/fleet"
	"app/models"
	"app/pricing"
	"app/support/geo"
	"app/tests"
)

// book requests a trip from Hoan Kiem and relays its events, which runs the
// first dispatch round (the queue is synchronous in tests).
func book(t *testing.T, client *laraveltest.Client) (models.Trip, *laraveltest.Client) {
	t.Helper()
	_, rider := tests.Rider(t, client)

	q := rider.PostJSON("/api/v1/quotes", map[string]any{"pickup": tests.HoanKiem, "dropoff": tests.Dropoff}).
		AssertCreated().JSON[pricing.Quote]()
	trip := rider.WithHeader("Idempotency-Key", "k").PostJSON("/api/v1/trips", map[string]any{"quote_id": q.ID}).
		AssertCreated().JSON[models.Trip]()

	relay(t, client)

	return trip, rider
}

func relay(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	if err := client.Tick("outbox-relay"); err != nil {
		t.Fatal(err)
	}
}

func pendingOffer(t *testing.T, client *laraveltest.Client, tripID int64) models.Offer {
	t.Helper()
	offer, err := model.Query[models.Offer]().WhereEq("trip_id", tripID).WhereEq("status", models.OfferPending).First(client.Context())
	if err != nil {
		t.Fatalf("no pending offer for trip %d: %v", tripID, err)
	}

	return offer
}

func status(t *testing.T, client *laraveltest.Client, driverID int64) fleet.Status {
	t.Helper()
	snapshot, err := fleet.Lookup(client.Context(), driverID)
	if err != nil {
		t.Fatal(err)
	}

	return snapshot.Status
}

func near(meters float64) geo.Point {
	return geo.Point{Lat: tests.HoanKiem.Lat + meters/111_200, Lng: tests.HoanKiem.Lng}
}

func TestTheNearestDriverGetsTheOffer(t *testing.T) {
	client := tests.New(t)
	queued := queuetest.New(client, queuetest.Only(dispatch.ExpireOffer{}))
	far, _ := tests.OnlineDriver(t, client, near(900))
	nearest, _ := tests.OnlineDriver(t, client, near(150))

	trip, _ := book(t, client)

	offer := pendingOffer(t, client, trip.ID)
	if offer.DriverID != nearest.ID {
		t.Fatalf("offer went to driver %d, want the nearest, %d", offer.DriverID, nearest.ID)
	}
	if got := status(t, client, nearest.ID); got != fleet.Reserved {
		t.Fatalf("nearest driver is %s, want reserved", got)
	}
	if got := status(t, client, far.ID); got != fleet.Available {
		t.Fatalf("other driver is %s, want available", got)
	}
	client.AssertDatabaseHas("trips", map[string]any{"id": trip.ID, "status": "matching", "offers_count": 1})
	queued.AssertPushed(func(job queuetest.Job[dispatch.ExpireOffer]) bool {
		return job.Job.OfferID == offer.ID && job.Delay == 10*time.Second
	})
}

func TestADeclinedOfferMovesToTheNextDriver(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client, queuetest.Only(dispatch.ExpireOffer{}))
	first, firstApp := tests.OnlineDriver(t, client, near(100))
	second, _ := tests.OnlineDriver(t, client, near(400))

	trip, _ := book(t, client)
	offer := pendingOffer(t, client, trip.ID)
	if offer.DriverID != first.ID {
		t.Fatalf("first offer went to %d, want %d", offer.DriverID, first.ID)
	}

	firstApp.PostJSON("/api/v1/driver/offers/"+itoa(offer.ID)+"/rejection", nil).AssertNoContent()
	relay(t, client)

	next := pendingOffer(t, client, trip.ID)
	if next.DriverID != second.ID {
		t.Fatalf("second offer went to %d, want %d", next.DriverID, second.ID)
	}
	if got := status(t, client, first.ID); got != fleet.Available {
		t.Fatalf("declining driver is %s, want available again", got)
	}
}

func TestAcceptingAssignsTheTripOnce(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client, queuetest.Only(dispatch.ExpireOffer{}))
	driver, driverApp := tests.OnlineDriver(t, client, near(100))

	trip, rider := book(t, client)
	offer := pendingOffer(t, client, trip.ID)

	driverApp.PostJSON("/api/v1/driver/offers/"+itoa(offer.ID)+"/acceptance", nil).
		AssertOK().
		AssertJSONPath("status", "driver_assigned").
		AssertJSONPath("driver_id", float64(driver.ID))
	driverApp.PostJSON("/api/v1/driver/offers/"+itoa(offer.ID)+"/acceptance", nil).AssertConflict()

	if got := status(t, client, driver.ID); got != fleet.OnTrip {
		t.Fatalf("driver is %s, want on_trip", got)
	}
	rider.GetJSON("/api/v1/trips/"+itoa(trip.ID)).
		AssertOK().
		AssertJSONPath("driver.driver_id", float64(driver.ID)).
		AssertJSONPath("driver.status", "on_trip")
}

func TestAnotherDriverCannotAnswerSomeoneElsesOffer(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client, queuetest.Only(dispatch.ExpireOffer{}))
	tests.OnlineDriver(t, client, near(100))
	_, intruder := tests.Driver(t, client)

	trip, _ := book(t, client)
	offer := pendingOffer(t, client, trip.ID)

	intruder.PostJSON("/api/v1/driver/offers/"+itoa(offer.ID)+"/acceptance", nil).AssertNotFound()
}

func TestAnUnansweredOfferExpiresAndMovesOn(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client, queuetest.Only(dispatch.ExpireOffer{}))
	first, firstApp := tests.OnlineDriver(t, client, near(100))
	second, _ := tests.OnlineDriver(t, client, near(400))

	trip, _ := book(t, client)
	offer := pendingOffer(t, client, trip.ID)

	client.Attempt(dispatch.ExpireOffer{OfferID: offer.ID}).AssertReleased()

	client.Travel(11 * time.Second)
	client.Attempt(dispatch.ExpireOffer{OfferID: offer.ID}).AssertSucceeded()
	relay(t, client)

	client.AssertDatabaseHas("trip_offers", map[string]any{"id": offer.ID, "status": "expired"})
	if next := pendingOffer(t, client, trip.ID); next.DriverID != second.ID {
		t.Fatalf("next offer went to %d, want %d", next.DriverID, second.ID)
	}
	if got := status(t, client, first.ID); got != fleet.Available {
		t.Fatalf("first driver is %s, want available", got)
	}
	firstApp.PostJSON("/api/v1/driver/offers/"+itoa(offer.ID)+"/acceptance", nil).AssertConflict()
}

func TestATripNobodyTakesIsCancelledAndTheHoldReleased(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client, queuetest.Only(dispatch.MatchTrip{}))

	trip, _ := book(t, client)
	client.Attempt(dispatch.MatchTrip{TripID: trip.ID}).AssertSucceeded()
	client.AssertDatabaseHas("trips", map[string]any{"id": trip.ID, "status": "matching"})

	client.Travel(91 * time.Second)
	client.Attempt(dispatch.MatchTrip{TripID: trip.ID}).AssertSucceeded()

	client.AssertDatabaseHas("trips", map[string]any{
		"id": trip.ID, "status": "cancelled", "cancel_reason": "no_drivers_available", "hold_status": "released",
	})
}

func TestOnlyOneOfManyConcurrentReservationsWins(t *testing.T) {
	client := tests.New(t)
	driver, _ := tests.OnlineDriver(t, client, near(100))
	ctx := client.Context()

	var wg sync.WaitGroup
	fences := make(chan int64, 200)
	for trip := range 200 {
		wg.Go(func() {
			fence, err := fleet.Reserve(ctx, driver.ID, int64(trip+1))
			if err != nil {
				t.Error(err)
			}
			fences <- fence
		})
	}
	wg.Wait()
	close(fences)

	winners := 0
	for fence := range fences {
		if fence != 0 {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("%d reservations won, want exactly 1", winners)
	}
}

func TestAStaleFenceCannotAssignOrRelease(t *testing.T) {
	client := tests.New(t)
	driver, _ := tests.OnlineDriver(t, client, near(100))
	ctx := client.Context()

	old, _ := fleet.Reserve(ctx, driver.ID, 1)
	if ok, _ := fleet.Release(ctx, driver.ID, 1, old); !ok {
		t.Fatal("releasing with the current fence should work")
	}
	current, _ := fleet.Reserve(ctx, driver.ID, 2)

	if ok, _ := fleet.Assign(ctx, driver.ID, 2, old); ok {
		t.Fatal("an old fence assigned the driver")
	}
	if ok, _ := fleet.Release(ctx, driver.ID, 2, old); ok {
		t.Fatal("an old fence released the driver")
	}
	if ok, _ := fleet.Assign(ctx, driver.ID, 2, current); !ok {
		t.Fatal("the current fence should assign")
	}
}

func TestRecoveryRequeuesTripsThatLostTheirJob(t *testing.T) {
	client := tests.New(t)
	queued := queuetest.New(client)
	_, rider := tests.Rider(t, client)

	q := rider.PostJSON("/api/v1/quotes", map[string]any{"pickup": tests.HoanKiem, "dropoff": tests.Dropoff}).JSON[pricing.Quote]()
	trip := rider.WithHeader("Idempotency-Key", "k").PostJSON("/api/v1/trips", map[string]any{"quote_id": q.ID}).JSON[models.Trip]()

	// The relay never ran: the event is stuck in the outbox...
	client.Travel(10 * time.Second)
	if _, err := dispatch.Recover(client.Context()); err != nil {
		t.Fatal(err)
	}

	queued.AssertPushed(func(job queuetest.Job[dispatch.MatchTrip]) bool { return job.Job.TripID == trip.ID })
}

func TestARepeatedEventIsHandledOnce(t *testing.T) {
	client := tests.New(t)
	queued := queuetest.New(client)
	_, rider := tests.Rider(t, client)

	q := rider.PostJSON("/api/v1/quotes", map[string]any{"pickup": tests.HoanKiem, "dropoff": tests.Dropoff}).JSON[pricing.Quote]()
	rider.WithHeader("Idempotency-Key", "k").PostJSON("/api/v1/trips", map[string]any{"quote_id": q.ID}).AssertCreated()

	event, err := model.Query[models.OutboxEvent]().WhereEq("type", "trip.requested").First(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	deliver := jobsDeliver(event)
	client.Attempt(deliver).AssertSucceeded()
	client.Attempt(deliver).AssertSucceeded()

	queued.AssertPushedTimes[dispatch.MatchTrip](1)
}
