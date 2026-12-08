package fleet

import (
	"context"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/redis"

	"app/services"
)

// SweepHeartbeats takes drivers who stopped sending locations out of search.
// It returns how many went offline.
func SweepHeartbeats(ctx context.Context) (int, error) {
	k := keysFor(ctx)
	client := redis.From(ctx)
	cutoff := date.Now(ctx).Add(-services.From(ctx).Fleet.HeartbeatTTL).UnixMilli()

	stale, err := client.ZRangeByScore(ctx, k.heartbeats(), &redis.ZRangeBy{
		Min: "-inf", Max: strconv.FormatInt(cutoff, 10), Count: 1000,
	}).Result()
	if err != nil {
		return 0, err
	}

	expired := 0
	for _, member := range stale {
		id, _ := strconv.ParseInt(member, 10, 64)
		n, err := expire.Run(ctx, client, []string{k.driver(id), k.available(), k.heartbeats()}, id, cutoff).Int64()
		if err != nil {
			return expired, err
		}
		expired += int(n)
	}

	return expired, nil
}

// SweepReservations frees drivers whose reservation outlived its offer, such
// as when the matcher died between reserving and offering. The fence makes a
// concurrent re-reservation safe: releasing with an old fence is a no-op.
func SweepReservations(ctx context.Context) (int, error) {
	k := keysFor(ctx)
	client := redis.From(ctx)
	now := date.Now(ctx).UnixMilli()

	due, err := client.ZRangeByScore(ctx, k.reservations(), &redis.ZRangeBy{
		Min: "-inf", Max: strconv.FormatInt(now, 10), Count: 1000,
	}).Result()
	if err != nil {
		return 0, err
	}

	released := 0
	for _, member := range due {
		id, _ := strconv.ParseInt(member, 10, 64)
		values, err := client.HMGet(ctx, k.driver(id), "status", "trip", "fence").Result()
		if err != nil {
			return released, err
		}
		if text(values[0]) != string(Reserved) {
			client.ZRem(ctx, k.reservations(), member)

			continue
		}
		trip, _ := strconv.ParseInt(text(values[1]), 10, 64)
		fence, _ := strconv.ParseInt(text(values[2]), 10, 64)

		ok, err := Release(ctx, id, trip, fence)
		if err != nil {
			return released, err
		}
		if ok {
			released++
		}
	}

	return released, nil
}

// WithLock runs fn only if this process wins a short Valkey lock, so a
// sweep that every worker ticks still runs once per interval cluster-wide.
func WithLock(ctx context.Context, name string, ttl time.Duration, fn func(ctx context.Context) error) error {
	ok, err := redis.From(ctx).SetNX(ctx, keysFor(ctx).lock(name), "1", ttl).Result()
	if err != nil || !ok {
		return err
	}

	return fn(ctx)
}
