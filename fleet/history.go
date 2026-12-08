package fleet

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.laravel.com/db"

	"app/services"
)

// Samples keep a thinned history of positions for reports and replays. Each
// server process buffers them in memory and a tick writes them in bulk, so
// the hot path never waits on Postgres (ADR-002)...
type sample struct {
	DriverID int64
	TripID   int64
	Location Location
	At       time.Time
}

var history struct {
	sync.Mutex
	counter atomic.Int64
	buffer  []sample
}

const maxBufferedSamples = 50_000

// Sample keeps every Nth update. When the buffer is full it drops the sample
// rather than grow without bound.
func Sample(ctx context.Context, driverID, tripID int64, loc Location, at time.Time) {
	every := int64(services.From(ctx).Fleet.SampleEvery)
	if every <= 0 || history.counter.Add(1)%every != 0 {
		return
	}

	history.Lock()
	defer history.Unlock()
	if len(history.buffer) < maxBufferedSamples {
		history.buffer = append(history.buffer, sample{DriverID: driverID, TripID: tripID, Location: loc, At: at})
	}
}

// FlushSamples writes buffered samples to driver_location_samples.
func FlushSamples(ctx context.Context) error {
	history.Lock()
	batch := history.buffer
	history.buffer = nil
	history.Unlock()

	for start := 0; start < len(batch); start += 1000 {
		end := min(start+1000, len(batch))
		if err := insertSamples(ctx, batch[start:end]); err != nil {
			return err
		}
	}

	return nil
}

func insertSamples(ctx context.Context, batch []sample) error {
	var sql strings.Builder
	args := make([]any, 0, len(batch)*7)
	sql.WriteString("INSERT INTO driver_location_samples (driver_id, trip_id, location, heading, speed_kmh, recorded_at) VALUES ")

	for i, s := range batch {
		if i > 0 {
			sql.WriteString(", ")
		}
		sql.WriteString("(?, NULLIF(?, 0), ST_SetSRID(ST_MakePoint(?, ?), 4326)::geography, ?, ?, ?)")
		args = append(args, s.DriverID, s.TripID, s.Location.Lng, s.Location.Lat, s.Location.Heading, s.Location.SpeedKmh, s.At)
	}

	if _, err := db.Exec(ctx, sql.String(), args...); err != nil {
		return fmt.Errorf("insert location samples: %w", err)
	}

	return nil
}
