#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
PORT=18787
TMPDIR_IG="$(mktemp -d)"
cleanup() { if [ -n "${PID:-}" ]; then kill "$PID" 2>/dev/null || true; wait "$PID" 2>/dev/null || true; fi; rm -rf "$TMPDIR_IG"; }
trap cleanup EXIT
# Build a temporary development binary so a single PID controls server shutdown.
go build -o "$TMPDIR_IG/impactguard" ./cmd/impactguard
"$TMPDIR_IG/impactguard" serve -fixture fixtures/homelab.json -listen "127.0.0.1:$PORT" >"$TMPDIR_IG/server.log" 2>&1 &
PID=$!
for _ in $(seq 1 50); do
  if curl -fsS "http://127.0.0.1:$PORT/api/v1/health" >/dev/null 2>&1; then break; fi
  sleep 0.2
done
curl -fsS "http://127.0.0.1:$PORT/api/v1/health"
printf '\n'
curl -fsS "http://127.0.0.1:$PORT/api/v1/impact?node=pool%3Acache_apps&scenario=failure" | python3 -c 'import json,sys; r=json.load(sys.stdin);assert r["observed_count"]>=1;print("Impact smoke passed:",r["observed_count"],"observed")'
printf 'Smoke passed.\n'
