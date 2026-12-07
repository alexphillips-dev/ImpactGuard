# Starter verification record — 2026-11-04

This historical record covers the original starter. Current dev preview checks are recorded in [the traceability matrix](testing/TRACEABILITY.md) and [the native package notes](integrations/UNRAID_DEV_PACKAGE.md).

Executed in an isolated Linux development container, **not** an Unraid host:

- `go test ./...` — pass (core model, analysis, Docker collector parser, HTTP API).
- `go vet ./...` — pass.
- `go test -race ./...` — pass.
- `./scripts/check.sh` — pass (format, tests, vet, fixtures, JS syntax).
- `./scripts/smoke.sh` — pass (localhost health and impact JSON response).
- `node --check internal/server/static/app.js` — pass.
- Synthetic graph validation — pass (24 nodes, 39 edges).

**Not performed:** actual Unraid plugin installation, Unraid 7/8 auth integration, browser visual screenshot, live Unraid storage/VM collectors, backup/restore tests, production security review, Windows script execution. Headless browser screenshot generation did not complete in this environment; do not claim UI visual parity from that attempt. Maintain truthful status in release notes and PR descriptions.
