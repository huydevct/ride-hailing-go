# Ride-hailing backend (Laravel for Go)

An API-only Laravel for Go application: a ride-hailing backend (GPS ingest, dispatch, trips, surge pricing). There is no frontend. Design and flow documentation lives in `docs/` (Vietnamese); start with `docs/system-design.md`, `docs/flows.md` and `docs/code-walkthrough.md`.

## Project Layout

- `bootstrap/app.go` — Application options (`bootstrap.Options()`), routes, middleware, database drivers, migrations, seeders, commands, schedule, listeners, jobs, and services.
- `routes/` — Route definitions (`api.go`, `bare.go` for the GPS WebSocket, `channels.go`).
- `handlers/` — Request handler packages organized by resource.
- `models/` — Database models (and `CurrentUser`).
- `services/` — Application services built in `services.New` and accessed via `services.From(ctx)`.
- `commands/` — Console commands and scheduled tasks.
- `jobs/` — Queued jobs.
- `events/` & `listeners/` — Application events and listeners.
- `database/` — Migrations, seeders, and factories.
- Domain packages: `fleet/` (driver state in Valkey, Lua scripts), `dispatch/` (matching, offers, recovery), `rides/` (trip state machine), `pricing/` (quotes, surge), `outbox/` (transactional outbox/inbox), `support/geo/`, `identity/` (JWT guards).
- `simulator/` — rider/driver clients used by the demo and load-test commands.
- `deploy/` — Postgres init SQL and Kubernetes manifests (kustomize); `docs/` — project documentation.
- `tests/feature/` — Feature and direct component tests using `tests.New(t)`.

## Commands

- Start Postgres + Valkey: `make up` (tests need them)
- Run tests: `go test -p 1 ./...` (`-p 1`: packages share one Valkey DB; filter with e.g. `go test ./tests/feature -run Offer`)
- Run app commands: `go run . <command>` (e.g. `go run . route:list`, `go run . list`, `go run . migrate`). The `laravel` CLI on this machine is the PHP one.
- Benchmarks and load tests: see `make help` and `docs/testing-and-benchmarks.md`
- Vet Go: `go vet ./...`
- Format Go: `gofmt -w .`

## Conventions

- Check the installed framework docs first. Never guess Laravel for Go APIs from Laravel PHP or other Go frameworks—use the `writing-laravel-go-apps` skill to locate and read the exact Markdown docs for the installed `go.laravel.com` version.
- Check sibling files before adding new code and match the application's existing patterns. Be disciplined about creating new folders—organize cleanly by domain, keep a model's authorization policy alongside the model (or in `policies/` if the project uses one), and group small sets of events or listeners together rather than splitting every type into its own file.
- Keep handlers lean and resource-oriented, using standard CRUD actions (`Index`, `Show`, `Create`, `Store`, `Edit`, `Update`, `Destroy`). When an operation doesn't fit those verbs, create a focused sub-resource handler package rather than adding custom verb functions to an existing resource.
- Write expressive, direct, idiomatic Go. Favor clear domain names, short cohesive functions, and shallow structure over layers of indirection (no speculative repositories or abstract wrappers). Use comments sparingly—only for a non-obvious *why*, never to narrate what the code does.
- Every trip status change goes through `rides.Transition`; every driver state change in Valkey is one Lua script in `fleet/scripts.go`. Lock order is always trip, then offer. Keep dispatch steps idempotent: the recovery sweep re-queues work freely.
- When behaviour, flows, schema or deployment change, update the matching file in `docs/`.
- Keep tests straightforward and focused on app behavior. Write HTTP feature tests (`client.Get`, `client.Post`, etc.) with subsystem fakes (`queuetest.New`, `mailtest.New`, etc.), and test jobs, listeners, and scheduled logic directly in their own test files. Verify changes with real tests rather than throwaway scripts, and do not test framework behavior itself.

## Skills

Load the relevant skill under `.agents/skills/` when working on these areas:

- `writing-laravel-go-apps` — Locating version-matched framework docs, application structure, resource handlers, action functions, and Go style.
- `database-and-models` — Models, queries, relationships, forward-only migrations, schema builder, and factories.
- `validation-and-input` — Typed request bodies (`r.Validate`), query structs (`r.Query`), `validation.For` rules, and custom rules.
- `auth-and-authorization` — Session/request authentication, `models.CurrentUser`, `auth.Ability` policies, and permission checks.
- `queues-and-workflows` — Queued jobs, durable workflows, events, listeners, and scheduled tasks.
- `testing-laravel-go-apps` — Writing feature tests, database/factory/seeder setup, faking subsystems, and testing jobs and scheduled code directly.
- `upgrading-laravel-go` — Upgrading `go.laravel.com` to the latest release and applying applicable changes from the bundled `docs/upgrade.md`.
