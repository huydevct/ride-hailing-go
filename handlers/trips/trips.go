package trips

import (
	"errors"
	"net/http"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/fleet"
	"app/models"
	"app/pricing"
	"app/rides"
)

type NewTrip struct {
	QuoteID string `json:"quote_id"`
}

func (f *NewTrip) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.QuoteID, rule.Required, rule.Max(64)))
}

// Store books a quoted ride. The Idempotency-Key header makes retries safe:
// the same key returns the same trip with 200 instead of 201.
func Store(r *web.Request) *web.Response {
	key := r.Header.Get("Idempotency-Key")
	if key == "" || len(key) > 128 {
		return web.Invalid("idempotency_key", "Send an Idempotency-Key header of at most 128 characters.")
	}

	form, err := r.Validate[NewTrip]()
	if err != nil {
		return web.Fail(err)
	}

	rider := models.CurrentRider(r)
	quote, err := pricing.FindQuote(r, form.QuoteID, rider.ID)
	if errors.Is(err, pricing.ErrQuoteNotFound) {
		return web.Invalid("quote_id", "The quote expired. Request a new one.")
	}
	if err != nil {
		return web.Fail(err)
	}

	trip, created, err := rides.Request(r, rider, quote, key)
	if err != nil {
		return web.Fail(err)
	}
	if !created {
		return web.JSON(trip)
	}

	return web.Created(trip)
}

// TripView is a trip with its driver's live position, for tracking.
type TripView struct {
	models.Trip
	Driver *fleet.Snapshot `json:"driver,omitempty"`
}

func Show(r *web.Request) *web.Response {
	trip, err := model.FromRoute[models.Trip](r, "trip")
	if err != nil {
		return web.Fail(err)
	}
	if trip.RiderID != models.CurrentRider(r).ID {
		return web.Abort(http.StatusNotFound)
	}

	view := TripView{Trip: trip}
	if trip.DriverID != nil && trip.Status.HasDriver() {
		snapshot, err := fleet.Lookup(r, *trip.DriverID)
		if err != nil {
			return web.Fail(err)
		}
		view.Driver = &snapshot
	}

	return web.JSON(view)
}
