package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createTripOffersTable(ctx context.Context) error {
	err := schema.Create(ctx, "trip_offers", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("trip_id").Constrained().CascadeOnDelete()
		table.ForeignID("driver_id").Constrained()
		table.String("status").Length(16)
		table.BigInteger("fence")
		table.BigInteger("eta_seconds")
		table.BigInteger("distance_m")
		table.Double("score")
		table.Timestamp("expires_at")
		table.Timestamp("responded_at").Nullable()
		table.Timestamps()

		table.Unique("trip_id", "driver_id")
		table.Index("status", "expires_at")
		table.Index("driver_id", "status")
	})
	if err != nil {
		return err
	}

	_, err = db.Exec(ctx, `CREATE UNIQUE INDEX trip_offers_one_pending_per_trip ON trip_offers (trip_id) WHERE status = 'pending'`)

	return err
}
