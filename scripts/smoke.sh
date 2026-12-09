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
snapshot=$(curl -fsS "http://127.0.0.1:$PORT/api/v1/status" | python3 -c 'import json,sys; print(json.load(sys.stdin)["snapshot_id"])')
planner="http://127.0.0.1:$PORT/api/v1/planner?node=pool%3Acache_apps&action=offline_pool"
curl -fsS "$planner&snapshot=$snapshot" | python3 -c 'import json,sys; r=json.load(sys.stdin); assert r["snapshot_id"] == sys.argv[1]; assert any(e["state"] == "broken" for e in r["relationships"]); print("Planner smoke passed")' "$snapshot"
test "$(curl -sS -o /dev/null -w '%{http_code}' "$planner&snapshot=$(printf '%064d' 0)")" = 409
steps='[{"node":"container:Radarr","action":"stop_container"},{"node":"pool:cache_apps","action":"offline_pool"},{"node":"container:Radarr","action":"start_container"},{"node":"pool:cache_apps","action":"restore_pool"},{"node":"container:Radarr","action":"start_container"}]'
curl -fsS --get --data-urlencode "snapshot=$snapshot" --data-urlencode "steps=$steps" --data-urlencode 'step=4' \
  "http://127.0.0.1:$PORT/api/v1/planner" | python3 -c '
import json, sys
r = json.load(sys.stdin)
assert r["snapshot_id"] == sys.argv[1] and r["step"] == 4
assert [s["status"] for s in r["timeline"]] == ["applied", "applied", "blocked", "applied", "applied"]
assert r["components"] == [] and r["relationships"] == []
print("Ordered Planner smoke passed")
' "$snapshot"
printf 'Smoke passed.\n'
