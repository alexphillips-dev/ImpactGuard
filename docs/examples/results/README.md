# Exact example reports

These JSON files are emitted by the current starter implementation from `fixtures/homelab.json`, generated with `go run ./cmd/impactguard analyze` and then pretty-printed. They are deterministic except for future model changes. The fixture is entirely synthetic; these are **not live health scans, verified recovery assessments, or production forecasts**.

- `cache_apps_failure.json` — pool impact.
- `bridge_network_change.json` — network attachment impact.
- `mariadb_update.json` — example of observed vs inferred callers.

Regenerate after impact-model changes and review diff along with unit tests. Source observation date in the sample is synthetic.
