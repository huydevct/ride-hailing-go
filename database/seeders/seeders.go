package seeders

import (
	"context"

	laravel "go.laravel.com"

	"app/database/factories"
)

var All = []laravel.Seeder{
	{Name: "database", Run: database, WithoutEvents: true},
}

// database creates a small cast for local development: 20 riders and 50
// drivers. Load tests and the demo create their own.
func database(ctx context.Context) error {
	if _, err := factories.Rider.CreateMany(ctx, 20); err != nil {
		return err
	}
	_, err := factories.Driver.CreateMany(ctx, 50)

	return err
}
