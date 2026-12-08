package dispatch

import (
	"context"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/fleet"
	"app/models"
	"app/services"
)

// Recover re-drives work that a crash may have dropped (ADR-005). Every
// matching step is idempotent, so re-queueing something still in flight is
// harmless; losing it is not. It returns how many jobs it queued.
//
//   - a trip still requested a few seconds after booking lost its event;
//   - a trip in matching with no pending offer and no recent change lost its
//     MatchTrip job (worker killed mid-round, retry not queued);
//   - a pending offer past its expiry lost its ExpireOffer job.
//
// Reservations that outlived their offer and drivers whose heartbeat stopped
// are swept from Valkey too.
func Recover(ctx context.Context) (int, error) {
	cfg := services.From(ctx).Dispatch
	now := date.Now(ctx)
	queued := 0

	stuck, err := model.Query[models.Trip]().
		WhereGroup(func(q *model.Builder[models.Trip]) *model.Builder[models.Trip] {
			return q.WhereEq("status", models.TripRequested).WhereLt("requested_at", now.Add(-5*time.Second))
		}).
		OrWhereGroup(func(q *model.Builder[models.Trip]) *model.Builder[models.Trip] {
			return q.WhereEq("status", models.TripMatching).
				WhereLt("updated_at", now.Add(-(cfg.OfferTimeout + 5*time.Second))).
				WhereRaw("NOT EXISTS (SELECT 1 FROM trip_offers o WHERE o.trip_id = trips.id AND o.status = 'pending')")
		}).
		Limit(500).
		Pluck[int64](ctx, "id")
	if err != nil {
		return queued, err
	}
	for _, id := range stuck {
		if _, err := queue.Dispatch(ctx, MatchTrip{TripID: id}); err != nil {
			return queued, err
		}
		queued++
	}

	overdue, err := model.Query[models.Offer]().
		WhereEq("status", models.OfferPending).
		WhereLt("expires_at", now.Add(-3*time.Second)).
		Limit(500).
		Pluck[int64](ctx, "id")
	if err != nil {
		return queued, err
	}
	for _, id := range overdue {
		if _, err := queue.Dispatch(ctx, ExpireOffer{OfferID: id}); err != nil {
			return queued, err
		}
		queued++
	}

	if _, err := fleet.SweepReservations(ctx); err != nil {
		return queued, err
	}
	_, err = fleet.SweepHeartbeats(ctx)

	return queued, err
}
