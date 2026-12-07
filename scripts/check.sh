#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
echo '[ImpactGuard] gofmt'
if [ -n "$(gofmt -l cmd internal)" ]; then echo 'Go files need gofmt';exit 1;fi
echo '[ImpactGuard] tests'
go test ./...
echo '[ImpactGuard] vet'
go vet ./...
echo '[ImpactGuard] fixture validation'
for f in fixtures/homelab.json fixtures/cases/shared-network.json fixtures/cases/ambiguous-share.json fixtures/cases/cyclic-services.json;do
  go run ./cmd/impactguard validate -fixture "$f"
done
if command -v node >/dev/null 2>&1;then echo '[ImpactGuard] JS syntax';node --check internal/server/static/app.js;fi
echo '[ImpactGuard] all checks passed'
