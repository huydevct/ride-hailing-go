package commands

import (
	"context"
	"flag"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/redis"

	"app/services"
)

// ChaosVerify checks the invariants that must hold once the system has
// settled after a crash (ADR-005): every trip is in a valid state, every
// payment hold is settled, and Valkey agrees with Postgres about who is busy.
type ChaosVerify struct {
	settle time.Duration
}

func (*ChaosVerify) Name() string { return "chaos:verify" }
func (*ChaosVerify) Description() string {
	return "Check trip, offer and driver invariants after a chaos run"
}

func (v *ChaosVerify) Flags(flags *flag.FlagSet) {
	flags.DurationVar(&v.settle, "settle", 0, "Wait this long before checking")
}

func (v *ChaosVerify) Run(ctx context.Context, c *console.Console) error {
	time.Sleep(v.settle)
	cfg := services.From(ctx)
	now := date.Now(ctx)
	failures := 0

	check := func(name, query string, args ...any) error {
		ids, err := db.Select[int64](ctx, query, args...)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			c.Line("  ok    " + name)

			return nil
		}
		failures++
		c.Error(fmt.Sprintf("  FAIL  %s: %d (e.g. %v)", name, len(ids), ids[:min(5, len(ids))]))

		return nil
	}

	c.Line("Postgres:")
	stale := now.Add(-(cfg.Dispatch.MatchDeadline + cfg.Dispatch.OfferTimeout + 15*time.Second))
	checks := []struct {
		name, query string
		args        []any
	}{
		{"no trip stuck in requested/matching past the deadline",
			"SELECT id FROM trips WHERE status IN ('requested', 'matching') AND requested_at < ?", []any{stale}},
		{"no pending offer long past its expiry",
			"SELECT id FROM trip_offers WHERE status = 'pending' AND expires_at < ?", []any{now.Add(-15 * time.Second)}},
		{"at most one pending offer per trip",
			"SELECT trip_id FROM trip_offers WHERE status = 'pending' GROUP BY trip_id HAVING count(*) > 1", nil},
		{"cancelled trips have their hold settled",
			"SELECT id FROM trips WHERE status = 'cancelled' AND hold_status = 'held'", nil},
		{"completed trips captured their hold",
			"SELECT id FROM trips WHERE status = 'completed' AND hold_status <> 'captured'", nil},
		{"trips with a driver are in a driver state",
			"SELECT id FROM trips WHERE driver_id IS NOT NULL AND status IN ('requested', 'matching')", nil},
		{"no driver holds two active trips",
			"SELECT driver_id FROM trips WHERE status IN ('driver_assigned', 'driver_arrived', 'in_progress') GROUP BY driver_id HAVING count(*) > 1", nil},
		{"every outbox event was published",
			"SELECT id FROM outbox_events WHERE published_at IS NULL AND created_at < ?", []any{now.Add(-time.Minute)}},
	}
	for _, ch := range checks {
		if err := check(ch.name, ch.query, ch.args...); err != nil {
			return err
		}
	}

	c.Line("Valkey vs Postgres:")
	if err := v.checkDrivers(ctx, c, &failures); err != nil {
		return err
	}

	if failures > 0 {
		return fmt.Errorf("%d invariants broken", failures)
	}
	c.Successf("All invariants hold.")

	return nil
}

// checkDrivers compares every busy driver in Valkey with Postgres: a reserved
// driver must have a pending offer, an on-trip driver an active trip.
func (v *ChaosVerify) checkDrivers(ctx context.Context, c *console.Console, failures *int) error {
	client := redis.From(ctx)
	prefix := "rh:{" + services.From(ctx).City + "}:driver:"
	var cursor uint64
	var orphans []string

	for {
		keys, next, err := client.Scan(ctx, cursor, prefix+"*", 1000).Result()
		if err != nil {
			return err
		}
		for _, key := range keys {
			values, err := client.HMGet(ctx, key, "status", "trip").Result()
			if err != nil {
				return err
			}
			status, _ := values[0].(string)
			trip, _ := values[1].(string)
			id, _ := strconv.ParseInt(strings.TrimPrefix(key, prefix), 10, 64)
			tripID, _ := strconv.ParseInt(trip, 10, 64)

			var query string
			switch status {
			case "reserved":
				query = "SELECT count(*) FROM trip_offers WHERE driver_id = ? AND trip_id = ? AND status = 'pending'"
			case "on_trip":
				query = "SELECT count(*) FROM trips WHERE driver_id = ? AND id = ? AND status IN ('driver_assigned', 'driver_arrived', 'in_progress')"
			default:
				continue
			}
			n, err := db.SelectOne[int64](ctx, query, id, tripID)
			if err != nil {
				return err
			}
			if n == 0 {
				orphans = append(orphans, fmt.Sprintf("%d:%s:%d", id, status, tripID))
			}
		}
		if cursor = next; cursor == 0 {
			break
		}
	}

	if len(orphans) == 0 {
		c.Line("  ok    every busy driver in Valkey matches Postgres")

		return nil
	}
	*failures++
	c.Error(fmt.Sprintf("  FAIL  busy drivers without a matching offer or trip: %d (e.g. %v)", len(orphans), orphans[:min(5, len(orphans))]))

	return nil
}
