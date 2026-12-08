package commands

import (
	"context"
	"flag"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/uber/h3-go/v4"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/redis"

	"app/simulator"
	"app/support/geo"
)

// BenchGeo compares three ways to find the 20 nearest drivers within a
// radius, with the same drivers and the same queries (ADR-001):
//
//   - Valkey GEOSEARCH on one sorted set;
//   - H3 cells in Valkey: one set per resolution-8 cell, gridDisk around the
//     pickup, then exact distances in Go;
//   - PostGIS: ST_DWithin on a GiST-indexed geography column, ordered by <->.
type BenchGeo struct {
	drivers  int
	queries  int
	radiusKm float64
	limit    int
}

func (*BenchGeo) Name() string { return "bench:geo" }
func (*BenchGeo) Description() string {
	return "Benchmark nearby-driver search: Valkey GEO vs H3 vs PostGIS"
}

func (b *BenchGeo) Flags(flags *flag.FlagSet) {
	flags.IntVar(&b.drivers, "drivers", 50000, "Drivers to index")
	flags.IntVar(&b.queries, "queries", 5000, "Searches to time per index")
	flags.Float64Var(&b.radiusKm, "radius", 3, "Search radius in km")
	flags.IntVar(&b.limit, "limit", 20, "Nearest drivers to return")
}

const benchResolution = 8

func (b *BenchGeo) Run(ctx context.Context, c *console.Console) error {
	rng := rand.New(rand.NewPCG(7, 7))
	points := make([]geo.Point, b.drivers)
	for i := range points {
		points[i] = simulator.RandomPoint(rng)
	}
	queries := make([]geo.Point, b.queries)
	for i := range queries {
		queries[i] = simulator.RandomPoint(rng)
	}

	client := redis.From(ctx)
	defer cleanBench(ctx, client)
	cleanBench(ctx, client)

	before, _ := usedMemory(ctx, client)
	c.Line(fmt.Sprintf("indexing %d drivers ...", b.drivers))
	if err := loadValkeyGeo(ctx, client, points); err != nil {
		return err
	}
	afterGeo, _ := usedMemory(ctx, client)
	if err := loadValkeyH3(ctx, client, points); err != nil {
		return err
	}
	afterH3, _ := usedMemory(ctx, client)
	if err := loadPostGIS(ctx, points); err != nil {
		return err
	}
	var pgBytes int64
	_ = db.SelectOneInto(ctx, &pgBytes, "SELECT pg_total_relation_size('bench_drivers')")

	k := gridDiskK(b.radiusKm)
	c.Line(fmt.Sprintf("timing %d searches, radius %.1f km, top %d (H3 res %d, k=%d) ...\n", b.queries, b.radiusKm, b.limit, benchResolution, k))

	results := []struct {
		name   string
		memory string
		search func(geo.Point) (int, error)
	}{
		{"Valkey GEOSEARCH", mib(afterGeo - before), func(p geo.Point) (int, error) { return searchValkeyGeo(ctx, client, p, b.radiusKm, b.limit) }},
		{"Valkey H3 cells", mib(afterH3 - afterGeo), func(p geo.Point) (int, error) { return searchValkeyH3(ctx, client, p, b.radiusKm, b.limit, k) }},
		{"PostGIS GiST", mib(pgBytes), func(p geo.Point) (int, error) { return searchPostGIS(ctx, p, b.radiusKm, b.limit) }},
	}

	c.Line(fmt.Sprintf("%-18s %-10s %-9s %-9s %-9s %-9s %s", "index", "memory", "p50", "p95", "p99", "qps*", "avg found"))
	for _, r := range results {
		latencies := make([]time.Duration, 0, len(queries))
		found := 0
		// Warm up so connection setup doesn't count...
		for _, q := range queries[:min(100, len(queries))] {
			if _, err := r.search(q); err != nil {
				return fmt.Errorf("%s: %w", r.name, err)
			}
		}
		started := time.Now()
		for _, q := range queries {
			t0 := time.Now()
			n, err := r.search(q)
			if err != nil {
				return fmt.Errorf("%s: %w", r.name, err)
			}
			latencies = append(latencies, time.Since(t0))
			found += n
		}
		s := simulator.Summarize(latencies)
		qps := float64(len(queries)) / time.Since(started).Seconds()
		c.Line(fmt.Sprintf("%-18s %-10s %-9s %-9s %-9s %-9.0f %.1f", r.name, r.memory, short(s.P50), short(s.P95), short(s.P99), qps, float64(found)/float64(len(queries))))
	}
	c.Line("\n* single client, sequential: latency-bound, not the server's capacity.")

	return nil
}

func loadValkeyGeo(ctx context.Context, client redis.Client, points []geo.Point) error {
	for start := 0; start < len(points); start += 5000 {
		locs := make([]*goredis.GeoLocation, 0, 5000)
		for i := start; i < min(start+5000, len(points)); i++ {
			locs = append(locs, &goredis.GeoLocation{Name: strconv.Itoa(i), Longitude: points[i].Lng, Latitude: points[i].Lat})
		}
		if err := client.GeoAdd(ctx, "bench:geo", locs...).Err(); err != nil {
			return err
		}
	}

	return nil
}

func loadValkeyH3(ctx context.Context, client redis.Client, points []geo.Point) error {
	_, err := client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for i, p := range points {
			cell, err := geo.Cell(p, benchResolution)
			if err != nil {
				return err
			}
			pipe.SAdd(ctx, "bench:h3:"+cell, i)
			pipe.HSet(ctx, "bench:pos", strconv.Itoa(i), fmt.Sprintf("%f,%f", p.Lat, p.Lng))
		}

		return nil
	})

	return err
}

func loadPostGIS(ctx context.Context, points []geo.Point) error {
	statements := []string{
		"DROP TABLE IF EXISTS bench_drivers",
		"CREATE TABLE bench_drivers (id int PRIMARY KEY, location geography(Point, 4326) NOT NULL)",
	}
	for _, s := range statements {
		if _, err := db.Exec(ctx, s); err != nil {
			return err
		}
	}
	for start := 0; start < len(points); start += 2000 {
		var sql strings.Builder
		args := []any{}
		sql.WriteString("INSERT INTO bench_drivers (id, location) VALUES ")
		for i := start; i < min(start+2000, len(points)); i++ {
			if i > start {
				sql.WriteString(",")
			}
			sql.WriteString("(?, ST_SetSRID(ST_MakePoint(?, ?), 4326)::geography)")
			args = append(args, i, points[i].Lng, points[i].Lat)
		}
		if _, err := db.Exec(ctx, sql.String(), args...); err != nil {
			return err
		}
	}
	for _, s := range []string{
		"CREATE INDEX bench_drivers_location ON bench_drivers USING gist (location)",
		"ANALYZE bench_drivers",
	} {
		if _, err := db.Exec(ctx, s); err != nil {
			return err
		}
	}

	return nil
}

func searchValkeyGeo(ctx context.Context, client redis.Client, p geo.Point, radius float64, limit int) (int, error) {
	found, err := client.GeoSearch(ctx, "bench:geo", &goredis.GeoSearchQuery{
		Longitude: p.Lng, Latitude: p.Lat, Radius: radius, RadiusUnit: "km", Sort: "ASC", Count: limit,
	}).Result()

	return len(found), err
}

func searchValkeyH3(ctx context.Context, client redis.Client, p geo.Point, radius float64, limit, k int) (int, error) {
	origin, err := h3.LatLngToCell(h3.NewLatLng(p.Lat, p.Lng), benchResolution)
	if err != nil {
		return 0, err
	}
	disk, err := h3.GridDisk(origin, k)
	if err != nil {
		return 0, err
	}
	keys := make([]string, len(disk))
	for i, cell := range disk {
		keys[i] = "bench:h3:" + cell.String()
	}

	ids, err := client.SUnion(ctx, keys...).Result()
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	positions, err := client.HMGet(ctx, "bench:pos", ids...).Result()
	if err != nil {
		return 0, err
	}

	distances := make([]float64, 0, len(ids))
	for _, v := range positions {
		s, _ := v.(string)
		lat, lng, _ := strings.Cut(s, ",")
		la, _ := strconv.ParseFloat(lat, 64)
		ln, _ := strconv.ParseFloat(lng, 64)
		if d := geo.DistanceKm(p, geo.Point{Lat: la, Lng: ln}); d <= radius {
			distances = append(distances, d)
		}
	}
	slices.Sort(distances)

	return min(limit, len(distances)), nil
}

func searchPostGIS(ctx context.Context, p geo.Point, radius float64, limit int) (int, error) {
	ids, err := db.Select[int](ctx, `
		SELECT id FROM bench_drivers
		WHERE ST_DWithin(location, ST_SetSRID(ST_MakePoint(?, ?), 4326)::geography, ?)
		ORDER BY location <-> ST_SetSRID(ST_MakePoint(?, ?), 4326)::geography
		LIMIT ?`, p.Lng, p.Lat, radius*1000, p.Lng, p.Lat, limit)

	return len(ids), err
}

// gridDiskK is how many rings of resolution-8 cells cover the radius: cell
// centres are about 0.8 km apart, plus one ring for the cell's own extent.
func gridDiskK(radiusKm float64) int {
	return int(radiusKm/0.8) + 1
}

func cleanBench(ctx context.Context, client redis.Client) {
	var cursor uint64
	for {
		keys, next, err := client.Scan(ctx, cursor, "bench:*", 1000).Result()
		if err != nil {
			return
		}
		if len(keys) > 0 {
			client.Del(ctx, keys...)
		}
		if cursor = next; cursor == 0 {
			break
		}
	}
	_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS bench_drivers")
}

func usedMemory(ctx context.Context, client redis.Client) (int64, error) {
	info, err := client.Info(ctx, "memory").Result()
	if err != nil {
		return 0, err
	}
	for line := range strings.SplitSeq(info, "\r\n") {
		if v, ok := strings.CutPrefix(line, "used_memory:"); ok {
			return strconv.ParseInt(v, 10, 64)
		}
	}

	return 0, nil
}

func mib(bytes int64) string { return fmt.Sprintf("%.1f MiB", float64(bytes)/(1<<20)) }

func short(d time.Duration) string {
	return fmt.Sprintf("%.2fms", float64(d.Microseconds())/1000)
}
