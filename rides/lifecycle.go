package rides

import (
	"context"
	"net/http"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/fleet"
	"app/models"
)

var ErrNotYourTrip = web.Errorf(http.StatusNotFound, "Trip not found.")

// Arrive, Start and Complete are the driver's progress through a trip.
func Arrive(ctx context.Context, tripID int64, driver *models.Driver) (models.Trip, error) {
	return progress(ctx, tripID, driver, models.TripDriverArrived, "arrived_at")
}

func Start(ctx context.Context, tripID int64, driver *models.Driver) (models.Trip, error) {
	return progress(ctx, tripID, driver, models.TripInProgress, "started_at")
}

// Complete ends the trip, captures the payment hold and frees the driver.
func Complete(ctx context.Context, tripID int64, driver *models.Driver) (models.Trip, error) {
	trip, err := progress(ctx, tripID, driver, models.TripCompleted, "completed_at")
	if err != nil {
		return trip, err
	}

	_, err = fleet.Release(ctx, driver.ID, trip.ID, 0)

	return trip, err
}

func progress(ctx context.Context, tripID int64, driver *models.Driver, to models.TripStatus, stamp string) (models.Trip, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (models.Trip, error) {
		trip, err := LockTrip(ctx, tripID)
		if err != nil {
			return trip, err
		}
		if trip.DriverID == nil || *trip.DriverID != driver.ID {
			return trip, ErrNotYourTrip
		}

		values := db.Values{stamp: date.Now(ctx)}
		if to == models.TripCompleted {
			values["hold_status"] = models.HoldCaptured
		}

		return trip, Transition(ctx, &trip, to, ActorDriver, values, "")
	})
}
