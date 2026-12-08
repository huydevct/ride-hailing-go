package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createTripsTables(ctx context.Context) error {
	err := schema.Create(ctx, "trips", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("rider_id").Constrained()
		table.ForeignID("driver_id").Nullable().Constrained()
		table.String("city").Length(16)
		table.String("status").Length(32)
		table.BigInteger("version").Default(1)

		table.Double("pickup_lat")
		table.Double("pickup_lng")
		table.Double("dropoff_lat")
		table.Double("dropoff_lng")
		table.String("pickup_cell").Length(16)
		table.BigInteger("distance_m")
		table.BigInteger("duration_s")
		table.Double("surge")
		table.BigInteger("fare")
		table.String("currency").Length(3).Default("VND")
		table.BigInteger("offers_count").Default(0)

		table.String("hold_status").Length(16)
		table.BigInteger("cancellation_fee").Default(0)
		table.String("cancelled_by").Length(16).Nullable()
		table.String("cancel_reason").Nullable()

		table.Timestamp("requested_at")
		table.Timestamp("assigned_at").Nullable()
		table.Timestamp("arrived_at").Nullable()
		table.Timestamp("started_at").Nullable()
		table.Timestamp("completed_at").Nullable()
		table.Timestamp("cancelled_at").Nullable()
		table.Timestamps()

		table.Index("status", "updated_at")
		table.Index("rider_id", "created_at")
	})
	if err != nil {
		return err
	}

	// The last line of defence against double assignment (ADR-004): even if
	// Valkey lost a reservation, Postgres refuses a second active trip per driver...
	statements := []string{
		`CREATE UNIQUE INDEX trips_one_active_trip_per_driver ON trips (driver_id)
			WHERE status IN ('driver_assigned', 'driver_arrived', 'in_progress')`,
		`CREATE UNIQUE INDEX trips_one_open_trip_per_rider ON trips (rider_id)
			WHERE status NOT IN ('completed', 'cancelled')`,
		`ALTER TABLE trips ADD CONSTRAINT trips_status_check CHECK (status IN
			('requested', 'matching', 'driver_assigned', 'driver_arrived', 'in_progress', 'completed', 'cancelled'))`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(ctx, statement); err != nil {
			return err
		}
	}

	return schema.Create(ctx, "trip_events", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("trip_id").Constrained().CascadeOnDelete()
		table.String("from_status").Length(32).Nullable()
		table.String("to_status").Length(32)
		table.String("actor").Length(32)
		table.String("note").Nullable()
		table.Timestamp("created_at").UseCurrent()
		table.Index("trip_id", "id")
	})
}
