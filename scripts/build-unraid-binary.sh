#!/usr/bin/env bash
set -euo pipefail

usage() {
    printf '%s\n' 'Usage: bash scripts/build-unraid-binary.sh OUTPUT | --scan-vulnerabilities BINARY' >&2
    exit 2
}

if [[ ${1:-} == --scan-vulnerabilities ]]; then
    (( $# == 2 )) || usage
    binary=$(realpath -- "$2")
else
    (( $# == 1 )) || usage
    output=$(realpath -m -- "$1")
fi
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
export GOTOOLCHAIN=go1.26.12 GOFLAGS='' GOEXPERIMENT='' GOWORK=off
export CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1

if [[ ${1:-} == --scan-vulnerabilities ]]; then
    scanner=(go run golang.org/x/vuln/cmd/govulncheck@v1.10.0)
    status=0
    "${scanner[@]}" ./cmd/impactguard || status=$?
    "${scanner[@]}" -mode=binary "$binary" || status=$?
    exit "$status"
else
    go build -buildvcs=false -trimpath -ldflags='-s -w -buildid= -X main.distribution=unraid' -o "$output" ./cmd/impactguard
fi
