#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
channel=dev
if [[ ${1:-} == --channel ]]; then
    if (( $# < 2 )) || [[ $2 != dev && $2 != main ]]; then
        printf '%s\n' 'Publication channel must be dev or main.' >&2
        exit 2
    fi
    channel=$2
    shift 2
fi
ref=$channel
if [[ ${1:-} != -* && -n ${1:-} ]]; then
    ref=$1
    shift
fi
if [[ $ref != "$channel" && ! $ref =~ ^[0-9a-f]{40}$ ]] || { [[ ${1:-} != --trust-key || $# != 2 ]] && [[ ${1:-} != --allow-unsigned || $# != 1 ]]; }; then
    printf '%s\n' 'Usage: bash scripts/verify-dev-publication.sh [--channel dev|main] [channel branch|commit SHA] [--trust-key PEM | --allow-unsigned]' >&2
    exit 2
fi
version=$(python3 - "$root/impactguard.plg" <<'PY'
import re
import sys
import xml.etree.ElementTree as xml

version = xml.parse(sys.argv[1]).getroot().get("version", "")
if re.fullmatch(r"[0-9]{4}\.[0-9]{2}\.[0-9]{2}\.[0-9]{2}", version) is None:
    raise SystemExit("Invalid local publication version")
print(version)
PY
)
archive=impactguard-$version-x86_64-1.txz
base=https://raw.githubusercontent.com/alexphillips-dev/ImpactGuard/$ref
destination=$(mktemp -d)
trap 'rm -rf -- "$destination"' EXIT
mkdir -- "$destination/archive"
paths=(impactguard.plg "archive/$archive" "archive/$archive.sha256")
if [[ $1 == --trust-key ]]; then
    paths+=(impactguard.plg.sig "archive/$archive.sha256.sig")
fi
for path in "${paths[@]}"; do
    curl --disable --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
        --retry 2 --max-time 40 "$base/$path" -o "$destination/$path"
    cmp -- "$root/$path" "$destination/$path"
done
bash "$root/scripts/test-unraid-package.sh" --channel "$channel" "$@" "$destination"
printf 'Published %s package %s verified at %s\n' "$channel" "$version" "$ref"
