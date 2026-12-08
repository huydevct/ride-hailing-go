package bootstrap

import (
	"context"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"

	"app/commands"
	"app/database/migrations"
	"app/database/schema"
	"app/database/seeders"
	"app/dispatch"
	"app/fleet"
	"app/jobs"
	"app/listeners"
	"app/outbox"
	"app/pricing"
	"app/routes"
	"app/services"
)

func Options() laravel.Options {
	return laravel.Options{
		Configure: configure,
		Routes: laravel.Routes{
			API:       routes.API,
			APIPrefix: "/api/v1",
			Bare:      routes.Bare,
			Channels:  routes.Channels,
			Health:    "/up",
		},
		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
			m.Proxies = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"}
		},

		Drivers:    []db.Driver{postgres.Driver},
		Migrations: migrations.All,
		Schema:     schema.Dumps,
		Seeders:    seeders.All,

		Commands:  commands.All,
		Schedule:  commands.Schedule,
		Listeners: listeners.All,
		Jobs:      jobs.All,
		Ticks:     Ticks,

		Services: laravel.BuildServices(services.New),
	}
}

func configure(cfg *config.Config, env *config.Env) {
	// Workers wait on Valkey for the next job instead of sleeping between
	// polls; a sleeping worker would add seconds to every match (ADR-005)...
	redisQueue := cfg.Queue.Connections["redis"]
	redisQueue.BlockFor = time.Second
	cfg.Queue.Connections["redis"] = redisQueue
}

// Ticks are the background loops of each process (docs/system-design.md).
var Ticks = []laravel.Tick{
	{
		Name:  "outbox-relay",
		Every: 100 * time.Millisecond,
		When:  isWorker,
		Run:   relayOutbox,
	},
	{
		Name:   "dispatch-recovery",
		Every:  5 * time.Second,
		Jitter: time.Second,
		When:   isWorker,
		Run: func(ctx context.Context) error {
			return fleet.WithLock(ctx, "dispatch-recovery", 4*time.Second, func(ctx context.Context) error {
				_, err := dispatch.Recover(ctx)

				return err
			})
		},
	},
	{
		Name:  "surge",
		Every: 15 * time.Second,
		When:  isWorker,
		Run: func(ctx context.Context) error {
			return fleet.WithLock(ctx, "surge", 14*time.Second, pricing.RecomputeSurge)
		},
	},
	{
		Name:          "location-samples",
		Every:         2 * time.Second,
		RunOnShutdown: true,
		When:          func(host laravel.Host) bool { return host.IsServer() },
		Run:           fleet.FlushSamples,
	},
}

// relayOutbox drains the outbox in batches so a burst doesn't wait a tick per batch.
func relayOutbox(ctx context.Context) error {
	for range 20 {
		n, err := outbox.Relay(ctx, 200, jobs.Deliver)
		if err != nil || n < 200 {
			return err
		}
	}

	return nil
}

func isWorker(host laravel.Host) bool { return host.IsWorker() }
