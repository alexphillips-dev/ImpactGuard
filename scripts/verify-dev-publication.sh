#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
ref=${1:-dev}
if (( $# > 1 )) || [[ $ref != dev && ! $ref =~ ^[0-9a-f]{40}$ ]]; then
    printf '%s\n' 'Usage: bash scripts/verify-dev-publication.sh [dev|commit SHA]' >&2
    exit 2
fi
version=$(python3 - "$root/impactguard.plg" <<'PY'
import re
import sys
import xml.etree.ElementTree as xml

version = xml.parse(sys.argv[1]).getroot().get("version", "")
if re.fullmatch(r"[0-9]{4}\.[0-9]{2}\.[0-9]{2}\.[0-9]{2}", version) is None:
    raise SystemExit("Invalid local dev version")
print(version)
PY
)
archive=impactguard-$version-x86_64-1.txz
base=https://raw.githubusercontent.com/alexphillips-dev/ImpactGuard/$ref
destination=$(mktemp -d)
trap 'rm -rf -- "$destination"' EXIT
mkdir -- "$destination/archive"
for path in impactguard.plg "archive/$archive" "archive/$archive.sha256"; do
    curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
        --retry 2 --max-time 40 "$base/$path" -o "$destination/$path"
    cmp -- "$root/$path" "$destination/$path"
done
bash "$root/scripts/test-unraid-package.sh" "$destination"
printf 'Published dev package %s verified at %s\n' "$version" "$ref"
