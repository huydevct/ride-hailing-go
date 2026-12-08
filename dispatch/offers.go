package dispatch

import (
	"context"
	"errors"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/fleet"
	"app/models"
	"app/outbox"
	"app/rides"
)

var (
	ErrOfferClosed  = web.Errorf(http.StatusConflict, "This offer is no longer open.")
	ErrOfferExpired = web.Errorf(http.StatusConflict, "This offer has expired.")
)

// OfferAnswered is the payload of offer.declined and offer.expired.
type OfferAnswered struct {
	OfferID  int64              `json:"offer_id"`
	TripID   int64              `json:"trip_id"`
	DriverID int64              `json:"driver_id"`
	Status   models.OfferStatus `json:"status"`
}

// Accept assigns the trip to the driver holding the offer. Locks are always
// taken trip first, then offer, the same order cancellation uses.
func Accept(ctx context.Context, offerID int64, driver *models.Driver) (models.Trip, error) {
	offer, err := driverOffer(ctx, offerID, driver)
	if err != nil {
		return models.Trip{}, err
	}

	assigned := false
	trip, err := db.TransactionValue(ctx, func(ctx context.Context) (models.Trip, error) {
		trip, err := rides.LockTrip(ctx, offer.TripID)
		if err != nil {
			return trip, err
		}
		offer, err := lockOpenOffer(ctx, offerID)
		if err != nil {
			return trip, err
		}
		if !date.Now(ctx).Before(offer.ExpiresAt) {
			return trip, ErrOfferExpired
		}

		// The fence proves this driver still holds the reservation this
		// offer was made under; a lapsed one fails here...
		ok, err := fleet.Assign(ctx, driver.ID, trip.ID, offer.Fence)
		if err != nil {
			return trip, err
		}
		if !ok {
			return trip, ErrOfferExpired
		}
		assigned = true

		now := date.Now(ctx)
		if err := rides.Transition(ctx, &trip, models.TripDriverAssigned, rides.ActorDriver, db.Values{
			"driver_id":   driver.ID,
			"assigned_at": now,
		}, ""); err != nil {
			return trip, err
		}
		if err := answer(ctx, &offer, models.OfferAccepted); err != nil {
			return trip, err
		}
		_, err = model.Query[models.Driver]().WhereEq("id", driver.ID).Increment(ctx, "offers_accepted", 1)

		return trip, err
	})
	if err != nil && assigned {
		_, rerr := fleet.Release(ctx, driver.ID, offer.TripID, 0)

		return trip, errors.Join(err, rerr)
	}

	return trip, err
}

// Decline frees the driver and lets dispatch try the next candidate.
func Decline(ctx context.Context, offerID int64, driver *models.Driver) error {
	offer, err := driverOffer(ctx, offerID, driver)
	if err != nil {
		return err
	}

	return closeOffer(ctx, offer, models.OfferDeclined)
}

// ExpireOffer closes an offer nobody answered in time.
type ExpireOffer struct {
	OfferID int64 `json:"offer_id"`
}

func (ExpireOffer) JobName() string { return "dispatch.expire_offer" }

func (ExpireOffer) JobOptions() queue.Options {
	return queue.Options{RetryFor: time.Minute}
}

func (j ExpireOffer) Handle(ctx context.Context) error {
	offer, err := model.Find[models.Offer](ctx, j.OfferID)
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if offer.Status != models.OfferPending {
		return nil
	}
	if wait := offer.ExpiresAt.Sub(date.Now(ctx)); wait > 0 {
		return queue.Release(wait)
	}

	err = closeOffer(ctx, offer, models.OfferExpired)
	if errors.Is(err, ErrOfferClosed) {
		return nil
	}

	return err
}

func closeOffer(ctx context.Context, offer models.Offer, status models.OfferStatus) error {
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := rides.LockTrip(ctx, offer.TripID); err != nil {
			return err
		}
		locked, err := lockOpenOffer(ctx, offer.ID)
		if err != nil {
			return err
		}
		if err := answer(ctx, &locked, status); err != nil {
			return err
		}

		return outbox.Record(ctx, "offer", offer.ID, "offer."+string(status), OfferAnswered{
			OfferID:  offer.ID,
			TripID:   offer.TripID,
			DriverID: offer.DriverID,
			Status:   status,
		})
	})
	if err != nil {
		return err
	}

	_, err = fleet.Release(ctx, offer.DriverID, offer.TripID, offer.Fence)

	return err
}

func driverOffer(ctx context.Context, offerID int64, driver *models.Driver) (models.Offer, error) {
	offer, err := model.Query[models.Offer]().WhereEq("id", offerID).WhereEq("driver_id", driver.ID).First(ctx)
	if db.IsNotFound(err) {
		return offer, web.Errorf(http.StatusNotFound, "Offer not found.")
	}

	return offer, err
}

func lockOpenOffer(ctx context.Context, offerID int64) (models.Offer, error) {
	offer, err := model.Query[models.Offer]().WhereEq("id", offerID).LockForUpdate().First(ctx)
	if err != nil {
		return offer, err
	}
	if offer.Status != models.OfferPending {
		return offer, ErrOfferClosed
	}
	return offer, nil
}

func answer(ctx context.Context, offer *models.Offer, status models.OfferStatus) error {
	return model.Update(ctx, offer, db.Values{"status": status, "responded_at": date.Now(ctx)})
}
