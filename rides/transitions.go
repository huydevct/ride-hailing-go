// Package rides owns the trip state machine (ADR-007). Every change goes
// through Transition, which checks the move is legal, applies it with
// optimistic concurrency on trips.version, appends a trip_events row and
// records an outbox event, all in the caller's transaction.
package rides

import (
	"context"
	"net/http"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
	"app/outbox"
)

// Actors that move a trip.
const (
	ActorRider      = "rider"
	ActorDriver     = "driver"
	ActorDispatcher = "dispatcher"
	ActorSystem     = "system"
)

// TripChanged is the payload of every trip.<status> outbox event.
type TripChanged struct {
	TripID   int64             `json:"trip_id"`
	RiderID  int64             `json:"rider_id"`
	DriverID *int64            `json:"driver_id"`
	From     models.TripStatus `json:"from"`
	To       models.TripStatus `json:"to"`
	Version  int64             `json:"version"`
	Actor    string            `json:"actor"`
}

// ErrStaleTrip means another writer moved the trip first; the caller should
// reload and decide again.
var ErrStaleTrip = web.Errorf(http.StatusConflict, "The trip was changed by someone else. Reload and try again.")

// Transition moves trip to status, writing values alongside. It must run
// inside a transaction; on success trip holds the stored row.
func Transition(ctx context.Context, trip *models.Trip, to models.TripStatus, actor string, values db.Values, note string) error {
	from := trip.Status
	if !from.CanBecome(to) {
		return web.Errorf(http.StatusConflict, "A %s trip cannot become %s.", from, to)
	}

	changes := db.Values{"status": to, "version": db.Raw("version + 1")}
	for column, value := range values {
		changes[column] = value
	}

	updated, err := model.Query[models.Trip]().
		WhereEq("id", trip.ID).
		WhereEq("version", trip.Version).
		Update(ctx, changes)
	if err != nil {
		return err
	}
	if updated == 0 {
		return ErrStaleTrip
	}
	if err := model.Refresh(ctx, trip); err != nil {
		return err
	}

	return record(ctx, trip, &from, actor, note)
}

func record(ctx context.Context, trip *models.Trip, from *models.TripStatus, actor, note string) error {
	event := models.TripEvent{
		TripID:    trip.ID,
		ToStatus:  string(trip.Status),
		Actor:     actor,
		CreatedAt: date.Now(ctx),
	}
	if from != nil {
		f := string(*from)
		event.FromStatus = &f
	}
	if note != "" {
		event.Note = &note
	}
	if err := model.Create(ctx, &event); err != nil {
		return err
	}

	payload := TripChanged{
		TripID:   trip.ID,
		RiderID:  trip.RiderID,
		DriverID: trip.DriverID,
		To:       trip.Status,
		Version:  trip.Version,
		Actor:    actor,
	}
	if from != nil {
		payload.From = *from
	}

	return outbox.Record(ctx, "trip", trip.ID, "trip."+string(trip.Status), payload)
}

// LockTrip reads a trip with FOR UPDATE so concurrent dispatchers serialize on it.
func LockTrip(ctx context.Context, id int64) (models.Trip, error) {
	return model.Query[models.Trip]().WhereEq("id", id).LockForUpdate().First(ctx)
}
