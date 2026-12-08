package migrations

import "go.laravel.com/db"

var All = []db.Migration{
	{Name: "0001_01_01_000001_create_cache_table", Run: createCacheTable},
	{Name: "0001_01_01_000002_create_jobs_table", Run: createJobsTable},
	{Name: "2026_12_08_000001_enable_postgis", Run: enablePostGIS, NoTransaction: true},
	{Name: "2026_12_08_000002_create_riders_and_drivers_tables", Run: createRidersAndDriversTables},
	{Name: "2026_12_08_000003_create_trips_tables", Run: createTripsTables},
	{Name: "2026_12_08_000004_create_trip_offers_table", Run: createTripOffersTable},
	{Name: "2026_12_08_000005_create_messaging_tables", Run: createMessagingTables},
	{Name: "2026_12_08_000006_create_driver_location_samples_table", Run: createDriverLocationSamplesTable},
}
