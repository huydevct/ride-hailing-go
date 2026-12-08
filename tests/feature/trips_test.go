package feature_test

import (
	"testing"

	"go.laravel.com/model"

	"app/models"
	"app/pricing"
	"app/tests"
)

func TestRequestingATripIsIdempotent(t *testing.T) {
	client := tests.New(t)
	_, rider := tests.Rider(t, client)

	q := rider.PostJSON("/api/v1/quotes", map[string]any{"pickup": tests.HoanKiem, "dropoff": tests.Dropoff}).
		AssertCreated().JSON[pricing.Quote]()

	first := rider.WithHeader("Idempotency-Key", "abc").PostJSON("/api/v1/trips", map[string]any{"quote_id": q.ID}).
		AssertCreated().
		AssertJSONPath("status", "requested").
		AssertJSONPath("fare", float64(q.Fare)).
		JSON[models.Trip]()

	rider.WithHeader("Idempotency-Key", "abc").PostJSON("/api/v1/trips", map[string]any{"quote_id": q.ID}).
		AssertOK().
		AssertJSONPath("id", float64(first.ID))

	client.AssertDatabaseCount("trips", 1)
	client.AssertDatabaseHas("outbox_events", map[string]any{"type": "trip.requested", "aggregate_id": first.ID})
	client.AssertDatabaseHas("trip_events", map[string]any{"trip_id": first.ID, "to_status": "requested", "actor": "rider"})
}

func TestReusingAKeyForAnotherQuoteIsRejected(t *testing.T) {
	client := tests.New(t)
	_, rider := tests.Rider(t, client)
	body := map[string]any{"pickup": tests.HoanKiem, "dropoff": tests.Dropoff}

	q1 := rider.PostJSON("/api/v1/quotes", body).JSON[pricing.Quote]()
	q2 := rider.PostJSON("/api/v1/quotes", body).JSON[pricing.Quote]()

	rider.WithHeader("Idempotency-Key", "k").PostJSON("/api/v1/trips", map[string]any{"quote_id": q1.ID}).AssertCreated()
	rider.WithHeader("Idempotency-Key", "k").PostJSON("/api/v1/trips", map[string]any{"quote_id": q2.ID}).AssertUnprocessable()
}

func TestARiderCannotHoldTwoOpenTrips(t *testing.T) {
	client := tests.New(t)
	_, rider := tests.Rider(t, client)
	body := map[string]any{"pickup": tests.HoanKiem, "dropoff": tests.Dropoff}

	q1 := rider.PostJSON("/api/v1/quotes", body).JSON[pricing.Quote]()
	q2 := rider.PostJSON("/api/v1/quotes", body).JSON[pricing.Quote]()

	rider.WithHeader("Idempotency-Key", "one").PostJSON("/api/v1/trips", map[string]any{"quote_id": q1.ID}).AssertCreated()
	rider.WithHeader("Idempotency-Key", "two").PostJSON("/api/v1/trips", map[string]any{"quote_id": q2.ID}).AssertConflict()
}

func TestTripsNeedAnIdempotencyKeyAndAFreshQuote(t *testing.T) {
	client := tests.New(t)
	_, rider := tests.Rider(t, client)

	rider.PostJSON("/api/v1/trips", map[string]any{"quote_id": "x"}).AssertUnprocessable()
	rider.WithHeader("Idempotency-Key", "k").PostJSON("/api/v1/trips", map[string]any{"quote_id": "missing"}).AssertUnprocessable()
}

func TestRidersOnlySeeTheirOwnTrips(t *testing.T) {
	client := tests.New(t)
	owner, _ := tests.Rider(t, client)
	_, stranger := tests.Rider(t, client)

	trip := models.Trip{RiderID: owner.ID, City: "test", Status: models.TripMatching, PickupCell: "x", HoldStatus: models.HoldHeld, RequestedAt: client.Now()}
	if err := model.Create(client.Context(), &trip); err != nil {
		t.Fatal(err)
	}

	stranger.GetJSON("/api/v1/trips/" + itoa(trip.ID)).AssertNotFound()
}

func TestRequestsWithoutATokenAreRejected(t *testing.T) {
	client := tests.New(t)
	_, driver := tests.Driver(t, client)

	client.PostJSON("/api/v1/quotes", map[string]any{}).AssertUnauthorized()
	// A driver token is not a rider token...
	driver.PostJSON("/api/v1/quotes", map[string]any{}).AssertUnauthorized()
}
