#!/usr/bin/env bash
set -euo pipefail

if (( $# != 1 )); then
    printf '%s\n' 'Usage: bash scripts/build-unraid-binary.sh OUTPUT' >&2
    exit 2
fi
output=$(realpath -m -- "$1")
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
GOTOOLCHAIN=go1.26.8 GOFLAGS='' GOEXPERIMENT='' GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 \
    go build -buildvcs=false -trimpath -ldflags='-s -w -buildid=' -o "$output" ./cmd/impactguard
