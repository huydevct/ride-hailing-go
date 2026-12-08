package migrations

import (
	"context"

	"go.laravel.com/db"
)

// Location samples are history for reports and replay, never the hot path (ADR-002)...
func createDriverLocationSamplesTable(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE driver_location_samples (
			id bigserial PRIMARY KEY,
			driver_id bigint NOT NULL,
			trip_id bigint NULL,
			location geography(Point, 4326) NOT NULL,
			heading real NULL,
			speed_kmh real NULL,
			recorded_at timestamptz NOT NULL
		)`,
		`CREATE INDEX driver_location_samples_location ON driver_location_samples USING gist (location)`,
		`CREATE INDEX driver_location_samples_driver_time ON driver_location_samples (driver_id, recorded_at)`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(ctx, statement); err != nil {
			return err
		}
	}

	return nil
}
