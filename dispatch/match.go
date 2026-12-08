package dispatch

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/redis"

	"app/fleet"
	"app/models"
	"app/outbox"
	"app/rides"
	"app/services"
	"app/support/geo"
)

// MatchTrip finds the next driver for a trip and offers it to them. It is
// queued when a trip is requested, when an offer is declined or expires, when
// a driver hands a trip back, and by the recovery sweep.
type MatchTrip struct {
	TripID int64 `json:"trip_id"`
}

func (MatchTrip) JobName() string { return "dispatch.match_trip" }

func (MatchTrip) JobOptions() queue.Options {
	return queue.Options{Tries: 3, Backoff: []time.Duration{time.Second}}
}

func (j MatchTrip) Handle(ctx context.Context) error {
	return Match(ctx, j.TripID)
}

// errTripMoved means the trip left matching, or got an offer, while we searched.
var errTripMoved = errors.New("dispatch: trip is no longer waiting for an offer")

// Match runs one dispatch round for a trip.
func Match(ctx context.Context, tripID int64) error {
	// One round per trip at a time, cluster-wide; a concurrent round would
	// only find the offer this one makes...
	unlock, ok, err := lockTrip(ctx, tripID)
	if err != nil || !ok {
		return err
	}
	defer unlock()

	trip, err := startMatching(ctx, tripID)
	if errors.Is(err, errTripMoved) {
		return nil
	}
	if err != nil {
		return err
	}

	cfg := services.From(ctx).Dispatch
	if date.Now(ctx).Sub(trip.RequestedAt) > cfg.MatchDeadline {
		return giveUp(ctx, tripID)
	}

	offered, err := model.Query[models.Offer]().WhereEq("trip_id", trip.ID).Pluck[int64](ctx, "driver_id")
	if err != nil {
		return err
	}
	excluded := make(map[int64]bool, len(offered))
	for _, id := range offered {
		excluded[id] = true
	}

	ranked, err := candidates(ctx, trip, excluded)
	if err != nil {
		return err
	}

	for _, candidate := range ranked {
		fence, err := fleet.Reserve(ctx, candidate.DriverID, trip.ID)
		if err != nil {
			return err
		}
		if fence == 0 {
			continue
		}

		err = makeOffer(ctx, trip.ID, candidate, fence)
		if err == nil {
			return nil
		}
		if _, rerr := fleet.Release(ctx, candidate.DriverID, trip.ID, fence); rerr != nil {
			return errors.Join(err, rerr)
		}
		if errors.Is(err, errTripMoved) {
			return nil
		}

		return err
	}

	return retryLater(ctx, trip.ID, cfg.RetryDelay)
}

// candidates searches rings of growing radius (1 → 2 → 3 km) and stops at
// the first ring with anyone in it.
func candidates(ctx context.Context, trip models.Trip, excluded map[int64]bool) ([]Ranked, error) {
	cfg := services.From(ctx).Dispatch
	pickup := geo.Point{Lat: trip.PickupLat, Lng: trip.PickupLng}

	for _, radius := range cfg.SearchRadiiKm {
		found, err := fleet.Nearby(ctx, pickup, radius, cfg.CandidateLimit+len(excluded))
		if err != nil {
			return nil, err
		}
		if ranked := Rank(found, pickup, excluded); len(ranked) > 0 {
			return ranked, nil
		}
	}

	return nil, nil
}

// startMatching moves a fresh trip from requested to matching and returns it
// if it is waiting for an offer.
func startMatching(ctx context.Context, tripID int64) (models.Trip, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (models.Trip, error) {
		trip, err := rides.LockTrip(ctx, tripID)
		if db.IsNotFound(err) {
			return trip, errTripMoved
		}
		if err != nil {
			return trip, err
		}

		if trip.Status == models.TripRequested {
			if err := rides.Transition(ctx, &trip, models.TripMatching, rides.ActorDispatcher, nil, ""); err != nil {
				return trip, err
			}
		}
		if trip.Status != models.TripMatching {
			return trip, errTripMoved
		}

		pending, err := hasPendingOffer(ctx, trip.ID)
		if err != nil {
			return trip, err
		}
		if pending {
			return trip, errTripMoved
		}

		return trip, nil
	})
}

func giveUp(ctx context.Context, tripID int64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		trip, err := rides.LockTrip(ctx, tripID)
		if err != nil {
			return err
		}
		pending, err := hasPendingOffer(ctx, trip.ID)
		if err != nil || pending || trip.Status != models.TripMatching {
			return err
		}

		return rides.CancelUnmatched(ctx, &trip)
	})
}

// OfferMade is the payload of offer.created: what the driver's app shows.
type OfferMade struct {
	OfferID    int64     `json:"offer_id"`
	TripID     int64     `json:"trip_id"`
	DriverID   int64     `json:"driver_id"`
	Pickup     geo.Point `json:"pickup"`
	Dropoff    geo.Point `json:"dropoff"`
	Fare       int64     `json:"fare"`
	ETASeconds int       `json:"eta_seconds"`
	DistanceM  int64     `json:"distance_m"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// makeOffer records the offer for a reserved driver, unless the trip moved on
// while we were reserving. The expiry job is pushed when the offer commits.
func makeOffer(ctx context.Context, tripID int64, candidate Ranked, fence int64) error {
	cfg := services.From(ctx).Dispatch

	return db.Transaction(ctx, func(ctx context.Context) error {
		trip, err := rides.LockTrip(ctx, tripID)
		if err != nil {
			return err
		}
		pending, err := hasPendingOffer(ctx, trip.ID)
		if err != nil {
			return err
		}
		if trip.Status != models.TripMatching || pending {
			return errTripMoved
		}

		now := date.Now(ctx)
		offer := models.Offer{
			TripID:     trip.ID,
			DriverID:   candidate.DriverID,
			Status:     models.OfferPending,
			Fence:      fence,
			ETASeconds: int64(candidate.ETASeconds),
			DistanceM:  int64(candidate.DistanceKm * 1000),
			Score:      candidate.Score,
			ExpiresAt:  now.Add(cfg.OfferTimeout),
		}
		if err := model.Create(ctx, &offer); err != nil {
			return err
		}
		if _, err := model.Query[models.Trip]().WhereEq("id", trip.ID).Increment(ctx, "offers_count", 1); err != nil {
			return err
		}
		if _, err := model.Query[models.Driver]().WhereEq("id", candidate.DriverID).Increment(ctx, "offers_received", 1); err != nil {
			return err
		}

		err = outbox.Record(ctx, "offer", offer.ID, "offer.created", OfferMade{
			OfferID:    offer.ID,
			TripID:     trip.ID,
			DriverID:   candidate.DriverID,
			Pickup:     geo.Point{Lat: trip.PickupLat, Lng: trip.PickupLng},
			Dropoff:    geo.Point{Lat: trip.DropoffLat, Lng: trip.DropoffLng},
			Fare:       trip.Fare,
			ETASeconds: candidate.ETASeconds,
			DistanceM:  offer.DistanceM,
			ExpiresAt:  offer.ExpiresAt,
		})
		if err != nil {
			return err
		}

		_, err = queue.Delay(cfg.OfferTimeout).Dispatch(ctx, ExpireOffer{OfferID: offer.ID})

		return err
	})
}

func hasPendingOffer(ctx context.Context, tripID int64) (bool, error) {
	return model.Query[models.Offer]().WhereEq("trip_id", tripID).WhereEq("status", models.OfferPending).Exists(ctx)
}

// retryLater queues another round when nobody was free. A short Valkey key
// collapses duplicate retry chains for the same trip into one.
func retryLater(ctx context.Context, tripID int64, delay time.Duration) error {
	key := fmt.Sprintf("rh:{%s}:retry:%d", services.From(ctx).City, tripID)
	first, err := redis.From(ctx).SetNX(ctx, key, "1", delay).Result()
	if err != nil || !first {
		return err
	}

	_, err = queue.Delay(delay).Dispatch(ctx, MatchTrip{TripID: tripID})

	return err
}

func lockTrip(ctx context.Context, tripID int64) (unlock func(), ok bool, err error) {
	key := "rh:{" + services.From(ctx).City + "}:matching:" + strconv.FormatInt(tripID, 10)
	client := redis.From(ctx)

	ok, err = client.SetNX(ctx, key, "1", 15*time.Second).Result()
	if err != nil || !ok {
		return func() {}, false, err
	}

	return func() { client.Del(context.WithoutCancel(ctx), key) }, true, nil
}
