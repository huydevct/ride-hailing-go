package rides

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/fleet"
	"app/models"
	"app/services"
)

const ReasonNoDrivers = "no_drivers_available"

// CancellationFee is what a rider pays to cancel at now: nothing before a
// driver is assigned or within the grace period after assignment, a flat fee
// once the driver has been on the way longer than that or has arrived.
func CancellationFee(cfg services.Pricing, trip models.Trip, now time.Time) int64 {
	switch trip.Status {
	case models.TripDriverAssigned:
		if trip.AssignedAt != nil && now.Sub(*trip.AssignedAt) <= cfg.FreeCancelAfterAssign {
			return 0
		}

		return cfg.CancellationFee
	case models.TripDriverArrived:
		return cfg.CancellationFee
	default:
		return 0
	}
}

// heldDriver is a driver to free once the cancelling transaction commits.
type heldDriver struct {
	DriverID int64 `db:"driver_id"`
	Fence    int64 `db:"fence"`
}

// CancelByRider ends the trip for good, charging the cancellation fee from
// the payment hold and releasing the rest.
func CancelByRider(ctx context.Context, tripID int64, rider *models.Rider, reason string) (models.Trip, error) {
	var held []heldDriver

	trip, err := db.TransactionValue(ctx, func(ctx context.Context) (models.Trip, error) {
		trip, err := LockTrip(ctx, tripID)
		if err != nil {
			return trip, err
		}
		if trip.RiderID != rider.ID {
			return trip, ErrNotYourTrip
		}
		if trip.Status == models.TripInProgress {
			return trip, web.Errorf(http.StatusConflict, "A trip in progress cannot be cancelled.")
		}

		now := date.Now(ctx)
		fee := CancellationFee(services.From(ctx).Pricing, trip, now)
		hold := models.HoldReleased
		if fee > 0 {
			hold = models.HoldCaptured
		}

		held, err = closePendingOffers(ctx, trip.ID)
		if err != nil {
			return trip, err
		}
		if trip.DriverID != nil {
			held = append(held, heldDriver{DriverID: *trip.DriverID})
		}

		return trip, Transition(ctx, &trip, models.TripCancelled, ActorRider, db.Values{
			"cancelled_at":     now,
			"cancelled_by":     ActorRider,
			"cancel_reason":    nullable(reason),
			"cancellation_fee": fee,
			"hold_status":      hold,
		}, reason)
	})
	if err != nil {
		return trip, err
	}

	return trip, releaseAll(ctx, trip.ID, held)
}

// CancelByDriver hands an assigned trip back to dispatch: the rider keeps
// their booking and the dispatcher looks for someone else.
func CancelByDriver(ctx context.Context, tripID int64, driver *models.Driver, reason string) (models.Trip, error) {
	trip, err := db.TransactionValue(ctx, func(ctx context.Context) (models.Trip, error) {
		trip, err := LockTrip(ctx, tripID)
		if err != nil {
			return trip, err
		}
		if trip.DriverID == nil || *trip.DriverID != driver.ID {
			return trip, ErrNotYourTrip
		}

		return trip, Transition(ctx, &trip, models.TripMatching, ActorDriver, db.Values{
			"driver_id":   nil,
			"assigned_at": nil,
			"arrived_at":  nil,
		}, "driver cancelled: "+reason)
	})
	if err != nil {
		return trip, err
	}

	_, err = fleet.Release(ctx, driver.ID, trip.ID, 0)

	return trip, err
}

// CancelUnmatched gives up on a trip nobody took before the deadline and
// releases the rider's payment hold in full.
func CancelUnmatched(ctx context.Context, trip *models.Trip) error {
	now := date.Now(ctx)

	return Transition(ctx, trip, models.TripCancelled, ActorSystem, db.Values{
		"cancelled_at":  now,
		"cancelled_by":  ActorSystem,
		"cancel_reason": ReasonNoDrivers,
		"hold_status":   models.HoldReleased,
	}, ReasonNoDrivers)
}

func closePendingOffers(ctx context.Context, tripID int64) ([]heldDriver, error) {
	return db.Select[heldDriver](ctx,
		`UPDATE trip_offers SET status = ?, responded_at = ?, updated_at = ?
		 WHERE trip_id = ? AND status = ? RETURNING driver_id, fence`,
		models.OfferCancelled, date.Now(ctx), date.Now(ctx), tripID, models.OfferPending)
}

func releaseAll(ctx context.Context, tripID int64, held []heldDriver) error {
	for _, h := range held {
		if _, err := fleet.Release(ctx, h.DriverID, tripID, h.Fence); err != nil {
			return err
		}
	}

	return nil
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}

	return &s
}
