#!/usr/bin/env bash
# Chaos: kill every queue worker with SIGKILL while offers are in flight,
# bring them back, and check that every trip still ends in a valid state.
# Needs `make up` (Postgres + Valkey). Builds its own binary and processes.
set -euo pipefail
cd "$(dirname "$0")/.."

BIN=${BIN:-./storage/framework/chaos-app}
LOG=storage/logs
URL=http://127.0.0.1:${SERVER_PORT:-8090}
export DISPATCH_MATCH_DEADLINE=${DISPATCH_MATCH_DEADLINE:-30}

go build -o "$BIN" .
pids=()
cleanup() { kill "${pids[@]}" 2>/dev/null || true; wait 2>/dev/null || true; }
trap cleanup EXIT

start_workers() {
  for i in 1 2; do
    "$BIN" queue:work --sleep=0 --concurrency=32 >"$LOG/chaos-worker-$i.log" 2>&1 &
    workers+=($!); pids+=($!)
  done
}

"$BIN" serve >"$LOG/chaos-serve.log" 2>&1 & pids+=($!)
workers=(); start_workers
sleep 2

echo "▶ 400 riders, 150 drivers who take 4s to accept; workers killed 2s in, while offers are pending"
"$BIN" loadtest:contention --url="$URL" --riders=400 --drivers=150 --accept-delay=4s --wait=30s &
load=$!

sleep 2
echo "✖ kill -9 ${workers[*]}"
kill -9 "${workers[@]}"
sleep 5
echo "↻ restarting workers"
workers=(); start_workers

wait $load || true
echo "… letting recovery settle past the ${DISPATCH_MATCH_DEADLINE}s match deadline"
"$BIN" chaos:verify --settle=$((DISPATCH_MATCH_DEADLINE + 30))s
