#!/bin/bash
set -euo pipefail
export PATH=/usr/bin:/usr/sbin:/bin:/sbin:/usr/local/sbin
export OPENSSL_CONF=/dev/null
umask 077

ref=${1:-dev}
if (( EUID != 0 || $# > 1 )) || [[ $ref != dev && ! $ref =~ ^[0-9a-f]{40}$ ]]; then
    printf '%s\n' 'Run install-verified [dev|commit SHA] as root.' >&2
    exit 2
fi

cache=/boot/config/plugins/impactguard
key=$cache/release-trust.pem
if [[ ! -d $cache || -L $cache || ! -f $key || -L $key ]]; then
    printf '%s\n' 'Enroll the trusted ImpactGuard release key before installing.' >&2
    exit 1
fi
read -r uid mode size <<< "$(stat -c '%u %a %s' -- "$key")"
if [[ $uid != 0 || ! $mode =~ ^[0-7]{3,4}$ ]] || (( (8#$mode & 8#022) != 0 || size > 4096 )); then
    printf '%s\n' 'The ImpactGuard release key must be root-owned and administrator-writable only.' >&2
    exit 1
fi

work=$(mktemp -d /tmp/impactguard-verified.XXXXXXXX)
trap 'rm -rf -- "$work"' EXIT
openssl pkey -pubin -in "$key" -outform DER > "$work/key.der"
if [[ $(stat -c '%s' -- "$work/key.der") != 44 ||
    $(od -An -N 12 -tx1 "$work/key.der" | tr -d ' \n') != 302a300506032b6570032100 ]]; then
    printf '%s\n' 'The ImpactGuard release key must be an Ed25519 public key.' >&2
    exit 1
fi

base=https://raw.githubusercontent.com/alexphillips-dev/ImpactGuard/$ref
download=(/usr/bin/curl --disable --fail --silent --show-error --proto '=https' --connect-timeout 10 --max-time 30)
"${download[@]}" --max-filesize 32768 "$base/impactguard.plg" -o "$work/impactguard.plg"
"${download[@]}" --max-filesize 64 "$base/impactguard.plg.sig" -o "$work/impactguard.plg.sig"
if [[ $(stat -c '%s' -- "$work/impactguard.plg.sig") != 64 ]] ||
    ! openssl pkeyutl -verify -pubin -inkey "$work/key.der" -keyform DER -rawin \
        -sigfile "$work/impactguard.plg.sig" -in "$work/impactguard.plg" >/dev/null 2>&1; then
    printf '%s\n' 'ImpactGuard manifest signature verification failed.' >&2
    exit 1
fi

# Unraid copies this exact verified local manifest for subsequent boots.
/usr/local/sbin/plugin install "$work/impactguard.plg"
