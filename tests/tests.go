package tests

import (
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/redis"

	"app/bootstrap"
)

// New returns a test client on the testing database (rolled back after each
// test) and a flushed Valkey database. Valkey has no transactions to roll
// back, so run the packages that use it one at a time: go test -p 1 ./...
func New(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	with = append([]laraveltest.Option{
		laraveltest.Env(map[string]string{
			"APP_ENV":              "testing",
			"APP_DEBUG":            "true",
			"BROADCAST_CONNECTION": "discard",
			"CACHE_STORE":          "memory",
			"OTEL_SDK_DISABLED":    "true",
			"QUEUE_CONNECTION":     "sync",
			"SESSION_DRIVER":       "memory",
		}),
		laraveltest.RefreshDatabase,
	}, with...)

	client := laraveltest.New(t, bootstrap.Options(), with...)
	if err := redis.From(client.Context()).FlushDB(client.Context()).Err(); err != nil {
		t.Fatalf("flush valkey: %v", err)
	}

	return client
}
