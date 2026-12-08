package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createRidersAndDriversTables(ctx context.Context) error {
	err := schema.Create(ctx, "riders", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("phone").Unique()
		table.Double("rating").Default(5.0)
		table.Timestamps()
	})
	if err != nil {
		return err
	}

	return schema.Create(ctx, "drivers", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("phone").Unique()
		table.String("vehicle_plate").Unique()
		table.String("vehicle_type").Default("car")
		table.Double("rating").Default(5.0)
		table.BigInteger("offers_received").Default(0)
		table.BigInteger("offers_accepted").Default(0)
		table.Timestamps()
	})
}
