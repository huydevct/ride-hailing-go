package pricing

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"go.laravel.com/date"
	"go.laravel.com/redis"

	"app/services"
	"app/support/geo"
)

// RecordDemand counts one ride request in its pickup cell, in per-minute
// buckets that the surge tick sums over a sliding window.
func RecordDemand(ctx context.Context, cell string) error {
	key := demandKey(ctx, date.Now(ctx))

	_, err := redis.From(ctx).TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.HIncrBy(ctx, key, cell, 1)
		pipe.Expire(ctx, key, 15*time.Minute)

		return nil
	})

	return err
}

// SurgeAt returns the current multiplier of a cell, 1.0 when there is none.
func SurgeAt(ctx context.Context, cell string) (float64, error) {
	value, err := redis.From(ctx).HGet(ctx, surgeKey(ctx), cell).Float64()
	if err == redis.Nil {
		return 1, nil
	}

	return value, err
}

// Surge computes the next multiplier for one cell (ADR-009):
//
//	ratio = demand in the window / available drivers now
//	raw   = clamp(1 + 0.5 × (ratio − 1), 1, cap)
//	next  = previous + α × (raw − previous)        (exponential smoothing)
//
// rounded to 0.1 so prices don't flicker between nearly equal values.
func Surge(demand, supply int, previous float64, cfg services.Pricing) float64 {
	if previous < 1 {
		previous = 1
	}

	ratio := float64(demand) / math.Max(float64(supply), 1)
	raw := math.Min(math.Max(1+0.5*(ratio-1), 1), cfg.SurgeCap)
	next := previous + cfg.SurgeAlpha*(raw-previous)

	return math.Round(next*10) / 10
}

// RecomputeSurge rebuilds every cell's multiplier from the demand window and
// the available drivers. A worker tick runs it under a lock, once per interval.
func RecomputeSurge(ctx context.Context) error {
	cfg := services.From(ctx).Pricing
	client := redis.From(ctx)

	demand, err := demandInWindow(ctx, cfg.SurgeWindow)
	if err != nil {
		return err
	}
	supply, err := supplyByCell(ctx, cfg.H3Resolution)
	if err != nil {
		return err
	}
	previous, err := client.HGetAll(ctx, surgeKey(ctx)).Result()
	if err != nil {
		return err
	}

	cells := map[string]bool{}
	for cell := range demand {
		cells[cell] = true
	}
	for cell := range previous {
		cells[cell] = true
	}

	set := map[string]any{}
	var drop []string
	for cell := range cells {
		prev, _ := strconv.ParseFloat(previous[cell], 64)
		next := Surge(demand[cell], supply[cell], prev, cfg)
		if next <= 1 {
			drop = append(drop, cell)

			continue
		}
		set[cell] = next
	}

	_, err = client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		if len(drop) > 0 {
			pipe.HDel(ctx, surgeKey(ctx), drop...)
		}
		if len(set) > 0 {
			pipe.HSet(ctx, surgeKey(ctx), set)
		}

		return nil
	})

	return err
}

// SurgeMap returns every cell with a multiplier above 1, for the heatmap.
func SurgeMap(ctx context.Context) (map[string]float64, error) {
	values, err := redis.From(ctx).HGetAll(ctx, surgeKey(ctx)).Result()
	if err != nil {
		return nil, err
	}

	surges := make(map[string]float64, len(values))
	for cell, v := range values {
		surges[cell], _ = strconv.ParseFloat(v, 64)
	}

	return surges, nil
}

func demandInWindow(ctx context.Context, window time.Duration) (map[string]int, error) {
	now := date.Now(ctx)
	client := redis.From(ctx)

	minutes := int(window / time.Minute)
	cmds := make([]*goredis.MapStringStringCmd, minutes)
	_, err := client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for i := range minutes {
			cmds[i] = pipe.HGetAll(ctx, demandKey(ctx, now.Add(-time.Duration(i)*time.Minute)))
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read demand: %w", err)
	}

	demand := map[string]int{}
	for _, cmd := range cmds {
		for cell, count := range cmd.Val() {
			n, _ := strconv.Atoi(count)
			demand[cell] += n
		}
	}

	return demand, nil
}

// supplyByCell counts available drivers per H3 cell by reading every
// position in the available GEO set, in batches. ZSCAN may repeat a member,
// so each driver is counted once...
func supplyByCell(ctx context.Context, resolution int) (map[string]int, error) {
	client := redis.From(ctx)
	key := prefix(ctx) + ":geo:available"
	supply := map[string]int{}
	counted := map[string]bool{}

	var cursor uint64
	for {
		members, next, err := client.ZScan(ctx, key, cursor, "", 1000).Result()
		if err != nil {
			return nil, err
		}

		names := make([]string, 0, len(members)/2)
		for i := 0; i < len(members); i += 2 {
			if !counted[members[i]] {
				counted[members[i]] = true
				names = append(names, members[i])
			}
		}
		if len(names) > 0 {
			positions, err := client.GeoPos(ctx, key, names...).Result()
			if err != nil {
				return nil, err
			}
			for _, pos := range positions {
				if pos == nil {
					continue
				}
				cell, err := geo.Cell(geo.Point{Lat: pos.Latitude, Lng: pos.Longitude}, resolution)
				if err == nil {
					supply[cell]++
				}
			}
		}

		cursor = next
		if cursor == 0 {
			return supply, nil
		}
	}
}

func demandKey(ctx context.Context, at time.Time) string {
	return prefix(ctx) + ":demand:" + at.UTC().Format("200601021504")
}

func surgeKey(ctx context.Context) string {
	return prefix(ctx) + ":surge"
}
