package migrations

import (
	"context"

	"go.laravel.com/db"
)

// PostGIS lives in its own schema so migrate:fresh, which drops everything in
// public, leaves the extension's views alone. DATABASE_URL puts the schema on
// the search path (search_path=public,extensions)...
func enablePostGIS(ctx context.Context) error {
	for _, statement := range []string{
		"CREATE SCHEMA IF NOT EXISTS extensions",
		"CREATE EXTENSION IF NOT EXISTS postgis SCHEMA extensions",
	} {
		if _, err := db.Exec(ctx, statement); err != nil {
			return err
		}
	}

	return nil
}
