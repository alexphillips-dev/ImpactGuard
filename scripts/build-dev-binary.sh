#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p dist
# This is a development binary, not a signed or tested Unraid plugin package.
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o dist/impactguard-linux-amd64 ./cmd/impactguard
sha256sum dist/impactguard-linux-amd64 > dist/impactguard-linux-amd64.sha256
printf 'Development binary generated. NOT a supported Unraid package.\n'
