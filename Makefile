SHELL := /bin/bash
APP   ?= go run .
URL   ?= http://127.0.0.1:8090

.PHONY: help up down migrate seed serve worker reverb app-up test lint fmt build docker-build \
        demo loadtest-location loadtest-contention loadtest-hotspot chaos-matching bench-geo matching-compare report

help: ## List targets
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-22s %s\n", $$1, $$2}'

up: ## Start Postgres + PostGIS and Valkey
	docker compose up -d --wait postgres valkey

down: ## Stop all containers (volumes are kept)
	docker compose --profile app down

migrate: ## Run migrations
	$(APP) migrate --force

seed: ## Seed 20 riders and 50 drivers
	$(APP) db:seed --force

serve: ## Run the API server (port from .env)
	$(APP) serve

worker: ## Run one queue worker (outbox relay, dispatch, recovery and surge ticks)
	$(APP) queue:work --sleep=0 --concurrency=32

reverb: ## Run the realtime WebSocket server (Pusher protocol)
	$(APP) reverb:start

app-up: ## Build and run api + 2 workers + reverb in Docker
	docker compose --profile app up -d --build

test: ## Unit and feature tests (needs `make up`; Valkey tests run one package at a time)
	go test -p 1 -count=1 ./...

lint: ## go vet + gofmt check
	go vet ./...
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)

fmt: ## Format Go code
	gofmt -w .

build: ## Build the binary into ./app
	CGO_ENABLED=1 go build -o app .

docker-build: ## Build the container image
	docker build -t ride-hailing:dev .

demo: ## 1 rider, 3 drivers: driver 1 declines, driver 2 accepts (needs serve + worker)
	$(APP) demo --url=$(URL)

loadtest-location: ## 20k driver sockets, one update every 2s = 10k updates/s
	$(APP) loadtest:location --url=$(URL) --drivers=20000 --interval=2s --duration=30s

loadtest-contention: ## 5,000 riders at once vs 1,000 drivers: nobody double-assigned
	$(APP) loadtest:contention --url=$(URL) --riders=5000 --drivers=1000 --wait=40s

loadtest-hotspot: ## "Concert ends": 3,000 riders around one point; watch surge rise
	$(APP) loadtest:contention --url=$(URL) --riders=3000 --drivers=300 --radius=0.4 --wait=40s
	curl -s $(URL)/api/v1/internal/surges | head -c 2000; echo

chaos-matching: ## kill -9 the workers while offers are pending, then check invariants
	./scripts/chaos-matching.sh

bench-geo: ## Nearby search: Valkey GEO vs H3 vs PostGIS with 50k drivers
	$(APP) bench:geo --drivers=50000 --queries=5000 --radius=3
	$(APP) bench:geo --drivers=50000 --queries=5000 --radius=1

matching-compare: ## Greedy vs batch (Hungarian) matching
	$(APP) matching:compare

report: ## Dispatch SLIs from the last hour
	$(APP) report:dispatch
