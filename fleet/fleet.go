package fleet

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"go.laravel.com/date"
	"go.laravel.com/redis"

	"app/services"
	"app/support/geo"
)

// ErrStale reports an update older than the one already stored.
var ErrStale = errors.New("fleet: location update is older than the stored one")

// ErrThrottled reports an update that arrived sooner than the minimum interval.
var ErrThrottled = errors.New("fleet: location update arrived too soon")

type Location struct {
	geo.Point
	Heading   float64 `json:"heading"`
	SpeedKmh  float64 `json:"speed_kmh"`
	Timestamp int64   `json:"ts"`
}

// Update is what storing a location tells the caller about the driver.
type Update struct {
	Status Status `json:"status"`
	TripID int64  `json:"trip_id,omitempty"`
}

// UpdateLocation stores a driver's newest position in one round trip.
func UpdateLocation(ctx context.Context, driverID int64, loc Location) (Update, error) {
	k := keysFor(ctx)
	now := date.Now(ctx).UnixMilli()
	if loc.Timestamp == 0 {
		loc.Timestamp = now
	}
	interval := services.From(ctx).Fleet.MinUpdateInterval.Milliseconds()

	res, err := updateLocation.Run(ctx, redis.From(ctx),
		[]string{k.driver(driverID), k.available(), k.heartbeats()},
		driverID, loc.Lat, loc.Lng, loc.Timestamp, loc.Heading, loc.SpeedKmh, now, interval,
	).Slice()
	if err != nil {
		return Update{}, fmt.Errorf("update location: %w", err)
	}

	switch res[0].(int64) {
	case -1:
		return Update{}, ErrStale
	case -2:
		return Update{}, ErrThrottled
	}
	trip, _ := strconv.ParseInt(res[2].(string), 10, 64)

	return Update{Status: Status(res[1].(string)), TripID: trip}, nil
}

// GoOnline makes a driver searchable; it returns the status they ended in.
func GoOnline(ctx context.Context, driverID int64, rating, acceptance float64) (Status, error) {
	k := keysFor(ctx)

	status, err := goOnline.Run(ctx, redis.From(ctx),
		[]string{k.driver(driverID), k.available(), k.heartbeats()},
		driverID, date.Now(ctx).UnixMilli(), rating, acceptance,
	).Text()

	return Status(status), err
}

func GoOffline(ctx context.Context, driverID int64) (Status, error) {
	k := keysFor(ctx)

	status, err := goOffline.Run(ctx, redis.From(ctx), []string{k.driver(driverID), k.available()}, driverID).Text()

	return Status(status), err
}

// Reserve holds an available driver for a trip. It returns the fencing token,
// or 0 when the driver is no longer available.
func Reserve(ctx context.Context, driverID, tripID int64) (int64, error) {
	k := keysFor(ctx)
	until := date.Now(ctx).Add(services.From(ctx).Fleet.ReservationTTL).UnixMilli()

	return reserve.Run(ctx, redis.From(ctx),
		[]string{k.driver(driverID), k.available(), k.reservations()},
		driverID, tripID, until,
	).Int64()
}

// Assign confirms a reservation. It reports false when the fence is stale.
func Assign(ctx context.Context, driverID, tripID, fence int64) (bool, error) {
	k := keysFor(ctx)

	n, err := assign.Run(ctx, redis.From(ctx),
		[]string{k.driver(driverID), k.reservations()}, driverID, tripID, fence,
	).Int64()

	return n == 1, err
}

// Release frees a driver from a trip. Pass fence 0 to release regardless of fence.
func Release(ctx context.Context, driverID, tripID, fence int64) (bool, error) {
	k := keysFor(ctx)

	n, err := release.Run(ctx, redis.From(ctx),
		[]string{k.driver(driverID), k.available(), k.reservations()}, driverID, tripID, fence,
	).Int64()

	return n == 1, err
}

type Candidate struct {
	DriverID       int64     `json:"driver_id"`
	Point          geo.Point `json:"location"`
	DistanceKm     float64   `json:"distance_km"`
	Heading        float64   `json:"heading"`
	Rating         float64   `json:"rating"`
	AcceptanceRate float64   `json:"acceptance_rate"`
}

// Nearby returns available drivers within radiusKm of p, nearest first.
func Nearby(ctx context.Context, p geo.Point, radiusKm float64, limit int) ([]Candidate, error) {
	k := keysFor(ctx)
	client := redis.From(ctx)

	found, err := client.GeoSearchLocation(ctx, k.available(), &goredis.GeoSearchLocationQuery{
		GeoSearchQuery: goredis.GeoSearchQuery{
			Longitude:  p.Lng,
			Latitude:   p.Lat,
			Radius:     radiusKm,
			RadiusUnit: "km",
			Sort:       "ASC",
			Count:      limit,
		},
		WithCoord: true,
		WithDist:  true,
	}).Result()
	if err != nil || len(found) == 0 {
		return nil, err
	}

	details := make([]*goredis.SliceCmd, len(found))
	_, err = client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for i, f := range found {
			id, _ := strconv.ParseInt(f.Name, 10, 64)
			details[i] = pipe.HMGet(ctx, k.driver(id), "heading", "rating", "accept")
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load candidates: %w", err)
	}

	candidates := make([]Candidate, 0, len(found))
	for i, f := range found {
		id, _ := strconv.ParseInt(f.Name, 10, 64)
		values := details[i].Val()
		candidates = append(candidates, Candidate{
			DriverID:       id,
			Point:          geo.Point{Lat: f.Latitude, Lng: f.Longitude},
			DistanceKm:     f.Dist,
			Heading:        float(values[0], 0),
			Rating:         float(values[1], 5),
			AcceptanceRate: float(values[2], 0.8),
		})
	}

	return candidates, nil
}

// Snapshot is a driver's live state, as riders tracking a trip see it.
type Snapshot struct {
	DriverID int64     `json:"driver_id"`
	Status   Status    `json:"status"`
	TripID   int64     `json:"trip_id,omitempty"`
	Point    geo.Point `json:"location"`
	Heading  float64   `json:"heading"`
	SeenAt   time.Time `json:"seen_at"`
}

func Lookup(ctx context.Context, driverID int64) (Snapshot, error) {
	values, err := redis.From(ctx).HMGet(ctx, keysFor(ctx).driver(driverID), "status", "trip", "lat", "lng", "heading", "seen").Result()
	if err != nil {
		return Snapshot{}, err
	}

	status := Offline
	if s, ok := values[0].(string); ok {
		status = Status(s)
	}
	trip, _ := strconv.ParseInt(text(values[1]), 10, 64)

	return Snapshot{
		DriverID: driverID,
		Status:   status,
		TripID:   trip,
		Point:    geo.Point{Lat: float(values[2], 0), Lng: float(values[3], 0)},
		Heading:  float(values[4], 0),
		SeenAt:   time.UnixMilli(int64(float(values[5], 0))),
	}, nil
}

func float(v any, fallback float64) float64 {
	f, err := strconv.ParseFloat(text(v), 64)
	if err != nil {
		return fallback
	}

	return f
}

func text(v any) string {
	s, _ := v.(string)

	return s
}
