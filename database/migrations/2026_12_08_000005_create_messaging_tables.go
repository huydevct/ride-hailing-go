package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createMessagingTables(ctx context.Context) error {
	err := schema.Create(ctx, "outbox_events", func(table *schema.Blueprint) {
		table.ID()
		table.String("aggregate_type").Length(32)
		table.BigInteger("aggregate_id")
		table.String("type").Length(64)
		table.JSONB("payload")
		table.Timestamp("created_at").UseCurrent()
		table.Timestamp("claimed_until").Nullable()
		table.Timestamp("published_at").Nullable()
	})
	if err != nil {
		return err
	}

	_, err = db.Exec(ctx, `CREATE INDEX outbox_events_unpublished ON outbox_events (id) WHERE published_at IS NULL`)
	if err != nil {
		return err
	}

	err = schema.Create(ctx, "inbox_events", func(table *schema.Blueprint) {
		table.String("consumer").Length(64)
		table.BigInteger("event_id")
		table.Timestamp("processed_at").UseCurrent()
		table.Primary("consumer", "event_id")
	})
	if err != nil {
		return err
	}

	return schema.Create(ctx, "idempotency_keys", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("rider_id").Constrained()
		table.String("key").Length(128)
		table.String("request_hash").Length(64)
		table.ForeignID("trip_id").Constrained().CascadeOnDelete()
		table.Timestamp("created_at").UseCurrent()
		table.Unique("rider_id", "key")
	})
}
