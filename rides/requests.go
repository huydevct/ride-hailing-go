package rides

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
	"app/pricing"
	"app/services"
)

var (
	ErrKeyReused = web.Errorf(http.StatusUnprocessableEntity, "This Idempotency-Key was already used for a different request.")
	ErrOpenTrip  = web.Errorf(http.StatusConflict, "You already have a trip in progress.")
)

// RequestHash fingerprints the parts of a request an Idempotency-Key must not change.
func RequestHash(quoteID string) string {
	sum := sha256.Sum256([]byte(quoteID))

	return hex.EncodeToString(sum[:])
}

// Request books the quoted ride. Retrying with the same Idempotency-Key
// returns the same trip with created=false instead of booking twice (ADR-008).
func Request(ctx context.Context, rider *models.Rider, quote pricing.Quote, key string) (trip models.Trip, created bool, err error) {
	hash := RequestHash(quote.ID)

	if trip, found, err := replay(ctx, rider.ID, key, hash); err != nil || found {
		return trip, false, err
	}

	trip, err = db.TransactionValue(ctx, func(ctx context.Context) (models.Trip, error) {
		return book(ctx, rider, quote, key, hash)
	})
	if db.IsUniqueViolation(err) {
		// A concurrent retry with the same key won, or the rider has another open trip...
		if trip, found, rerr := replay(ctx, rider.ID, key, hash); rerr != nil || found {
			return trip, false, rerr
		}

		return models.Trip{}, false, ErrOpenTrip
	}
	if err != nil {
		return models.Trip{}, false, err
	}

	// The trip is booked: a missed demand count only skews surge a little,
	// so it must not turn the booking into an error.
	if err := pricing.RecordDemand(ctx, quote.PickupCell); err != nil {
		slog.WarnContext(ctx, "record demand", "trip_id", trip.ID, "error", err)
	}

	return trip, true, nil
}

func book(ctx context.Context, rider *models.Rider, quote pricing.Quote, key, hash string) (models.Trip, error) {
	now := date.Now(ctx)
	trip := models.Trip{
		RiderID:     rider.ID,
		City:        services.From(ctx).City,
		Status:      models.TripRequested,
		PickupLat:   quote.Pickup.Lat,
		PickupLng:   quote.Pickup.Lng,
		DropoffLat:  quote.Dropoff.Lat,
		DropoffLng:  quote.Dropoff.Lng,
		PickupCell:  quote.PickupCell,
		DistanceM:   quote.DistanceM,
		DurationS:   quote.DurationS,
		Surge:       quote.Surge,
		Fare:        quote.Fare,
		HoldStatus:  models.HoldHeld,
		RequestedAt: now,
	}
	if err := model.Create(ctx, &trip); err != nil {
		return models.Trip{}, err
	}

	idem := models.IdempotencyKey{RiderID: rider.ID, Key: key, RequestHash: hash, TripID: trip.ID, CreatedAt: now}
	if err := model.Create(ctx, &idem); err != nil {
		return models.Trip{}, err
	}

	return trip, record(ctx, &trip, nil, ActorRider, "")
}

func replay(ctx context.Context, riderID int64, key, hash string) (models.Trip, bool, error) {
	idem, err := model.Query[models.IdempotencyKey]().WhereEq("rider_id", riderID).WhereEq("key", key).First(ctx)
	if db.IsNotFound(err) {
		return models.Trip{}, false, nil
	}
	if err != nil {
		return models.Trip{}, false, err
	}
	if idem.RequestHash != hash {
		return models.Trip{}, false, ErrKeyReused
	}

	trip, err := model.Find[models.Trip](ctx, idem.TripID)
	if err != nil {
		return models.Trip{}, false, err
	}

	return trip, true, nil
}
