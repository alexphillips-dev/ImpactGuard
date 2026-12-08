#!/usr/bin/env bash
set -euo pipefail
umask 022

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
version=
output=$root
dry_run=false
trust_mode=
signing_key=

usage() {
    printf '%s\n' 'Usage: bash scripts/build-unraid.sh --version YYYY.MM.DD.NN [--output DIR] [--dry-run] [--signing-key PEM | --unsigned]'
}
while (( $# )); do
    case $1 in
        --version)
            (( $# >= 2 )) || { usage >&2; exit 2; }
            version=$2
            shift 2
            ;;
        --output)
            (( $# >= 2 )) || { usage >&2; exit 2; }
            output=$2
            shift 2
            ;;
        --dry-run)
            dry_run=true
            shift
            ;;
        --signing-key)
            if (( $# < 2 )) || [[ -n $trust_mode ]]; then usage >&2; exit 2; fi
            signing_key=$(realpath -e -- "$2")
            trust_mode=signed
            shift 2
            ;;
        --unsigned)
            [[ -z $trust_mode ]] || { usage >&2; exit 2; }
            trust_mode=unsigned
            shift
            ;;
        --help|-h)
            usage
            exit 0
            ;;
        *)
            usage >&2
            exit 2
            ;;
    esac
done
if [[ ! $version =~ ^[0-9]{4}\.[0-9]{2}\.[0-9]{2}\.[0-9]{2}$ ]]; then
    usage >&2
    exit 2
fi
release_day=${version%.*}
if ! date -u -d "${release_day//./-}" +%F >/dev/null 2>&1; then
    printf '%s\n' 'Invalid calendar date in package version.' >&2
    exit 2
fi

archive=impactguard-$version-x86_64-1.txz
printf 'Dev package %s\nArchive %s/archive/%s\nManifest %s/impactguard.plg\n' "$version" "$output" "$archive" "$output"
[[ $dry_run == false ]] || exit 0
if [[ -z $trust_mode ]]; then
    printf '%s\n' 'Supply an offline Ed25519 signing key, or specify --unsigned for the compatibility dev lane.' >&2
    exit 2
fi

cd -- "$root"
output=$(realpath -m -- "$output")
if [[ $trust_mode == unsigned && $output == "$root" ]]; then
    printf '%s\n' 'Unsigned compatibility builds require an explicit --output directory outside the publication root.' >&2
    exit 2
fi
source_dir=integrations/unraid7/web
static_dir=internal/server/static
template=integrations/unraid7/impactguard.plg.in
native_sources=(ImpactGuard.page ImpactGuardNavigation.page ImpactGuardDashboard.page api.php bridge.php native.php i18n.php dashboard.js README.md)
native_workers=(scripts/impactguard-signal scripts/impactguard-notify scripts/impactguard-watch
    event/disks_mounted/impactguard event/unmounting_disks/impactguard event/docker_started/impactguard)
icon="$static_dir/impactguard.png"
for source in LICENSE "$template" integrations/unraid7/install-verified.sh "$static_dir/index.html" "$static_dir/impactguard.svg" "$static_dir/navigation.css" "$static_dir/locales/manifest.json" "$icon"; do
    if [[ ! -f $source || -L $source ]]; then
        printf 'Missing or invalid package source: %s\n' "$source" >&2
        exit 1
    fi
done

mkdir -p -- "$output/archive"
if [[ $trust_mode == unsigned && ( -e $output/impactguard.plg.sig || -L $output/impactguard.plg.sig ) ]]; then
    printf '%s\n' 'Cannot replace signed release output with an unsigned build.' >&2
    exit 1
fi
stage=$(mktemp -d "${TMPDIR:-/tmp}/impactguard-build.XXXXXXXX")
publish=
cleanup() {
    rm -rf -- "$stage"
    if [[ -n $publish ]]; then rm -rf -- "$publish"; fi
}
trap cleanup EXIT
files=$stage/files
web=$files/usr/local/emhttp/plugins/impactguard
libexec=$files/usr/local/libexec/impactguard
mkdir -p -- "$web/assets/$version/locales" "$web/images" "$libexec" "$files/install"

for relative in "${native_sources[@]}" "${native_workers[@]}"; do
    source=$source_dir/$relative
    if [[ ! -f $source || -L $source ]]; then
        printf 'Missing or invalid package source: %s\n' "$source" >&2
        exit 1
    fi
    mkdir -p -- "$web/$(dirname -- "$relative")"
    # The WebGUI requires a literal LF around the .page header separator.
    sed 's/\r$//' "$source" > "$web/$relative"
done
for relative in "${native_workers[@]}"; do
    chmod 0755 -- "$web/$relative"
done
shopt -s nullglob
assets=("$static_dir/"*.js "$static_dir/"*.css)
if (( ${#assets[@]} == 0 )); then
    printf '%s\n' 'No browser assets are available to package.' >&2
    exit 1
fi
for source in "${assets[@]}"; do
    if [[ ! -f $source || -L $source ]]; then
        printf 'Missing or invalid browser asset: %s\n' "$source" >&2
        exit 1
    fi
    install -m 0644 -- "$source" "$web/assets/$version/${source##*/}"
done
if [[ -L $static_dir/locales ]]; then
    printf 'Invalid locale catalog directory.\n' >&2
    exit 1
fi
for source in "$static_dir/locales/"*.json; do
    if [[ ! -f $source || -L $source ]]; then
        printf 'Missing or invalid locale catalog: %s\n' "$source" >&2
        exit 1
    fi
    install -m 0644 -- "$source" "$web/assets/$version/locales/${source##*/}"
done
install -m 0644 -- "$static_dir/impactguard.svg" "$web/assets/$version/"
install -m 0644 -- "$icon" "$web/images/"
install -m 0644 -- "$static_dir/index.html" "$libexec/index.html"
install -m 0755 -- integrations/unraid7/install-verified.sh "$libexec/install-verified"
sed 's/\r$//' LICENSE > "$libexec/LICENSE"
printf '%s\n' "$version" > "$libexec/version"
cat > "$files/install/slack-desc" <<'EOF'
impactguard: ImpactGuard (read-only maintenance planning)
impactguard:
impactguard: Inspect potential downstream impact for Unraid Docker, storage
impactguard: and virtual machine resources in the Unraid WebGUI.
impactguard:
impactguard: This is a development package.
impactguard:
impactguard:
impactguard:
impactguard:
impactguard:
EOF

bash "$root/scripts/build-unraid-binary.sh" "$libexec/impactguard"
chmod 0755 -- "$libexec/impactguard"

LC_ALL=C tar -C "$files" --sort=name --format=ustar --mtime="@${SOURCE_DATE_EPOCH:-0}" \
    --owner=0 --group=0 --numeric-owner -cf - \
    install/slack-desc usr/local/emhttp/plugins/impactguard usr/local/libexec/impactguard |
    xz --threads=1 --check=crc64 -c > "$stage/$archive"

digest=$(sha256sum -- "$stage/$archive")
digest=${digest%% *}
printf '%s  %s\n' "$digest" "$archive" > "$stage/$archive.sha256"
archive_sig=
update_attr=' pluginURL="https://raw.githubusercontent.com/alexphillips-dev/ImpactGuard/dev/impactguard.plg"'
if [[ $trust_mode == signed ]]; then
    export OPENSSL_CONF=/dev/null
    [[ -f $signing_key ]] || { printf '%s\n' 'Signing key must be a local PEM file.' >&2; exit 1; }
    read -r key_uid key_mode <<< "$(stat -c '%u %a' -- "$signing_key")"
    if [[ $key_uid != "$EUID" || ! $key_mode =~ ^[0-7]{3,4}$ ]] || (( (8#$key_mode & 8#077) != 0 )); then
        printf '%s\n' 'The signing key must be accessible only to the local signer.' >&2
        exit 1
    fi
    openssl pkey -in "$signing_key" -pubout -outform DER > "$stage/key.der"
    if [[ $(stat -c '%s' -- "$stage/key.der") != 44 ||
          $(od -An -N 12 -tx1 "$stage/key.der" | tr -d ' \n') != 302a300506032b6570032100 ]]; then
        printf '%s\n' 'Signing key must be Ed25519.' >&2
        exit 1
    fi
    openssl pkeyutl -sign -inkey "$signing_key" -rawin -in "$stage/$archive.sha256" -out "$stage/$archive.sha256.sig"
    archive_sig=$(base64 -w 0 -- "$stage/$archive.sha256.sig")
    # The stock updater executes a downloaded manifest before a plugin can verify it.
    update_attr=
fi
sed -e "s|@@VERSION@@|$version|g" -e "s|@@SHA256@@|$digest|g" -e "s| pluginURL=\"@@UPDATE_URL@@\"|$update_attr|g" \
    -e "s|@@TRUST_MODE@@|$trust_mode|g" -e "s|@@ARCHIVE_SIG@@|$archive_sig|g" "$template" > "$stage/impactguard.plg"
if [[ $trust_mode == signed ]]; then
    openssl pkeyutl -sign -inkey "$signing_key" -rawin -in "$stage/impactguard.plg" -out "$stage/impactguard.plg.sig"
fi

if [[ -e $output/archive/$archive ]] && ! cmp -s -- "$stage/$archive" "$output/archive/$archive"; then
    printf '%s\n' 'The requested version already has different package bytes. Use a new version.' >&2
    exit 1
fi

# Tar staging needs Linux permission semantics. Publish through a sibling directory so final file renames use one filesystem.
publish=$(mktemp -d "$output/.impactguard-publish.XXXXXXXX")
install -m 0644 -- "$stage/$archive" "$stage/$archive.sha256" "$stage/impactguard.plg" "$publish/"
if [[ $trust_mode == signed ]]; then
    install -m 0644 -- "$stage/$archive.sha256.sig" "$stage/impactguard.plg.sig" "$publish/"
    mv -fT -- "$publish/$archive.sha256.sig" "$output/archive/$archive.sha256.sig"
    mv -fT -- "$publish/impactguard.plg.sig" "$output/impactguard.plg.sig"
fi
mv -fT -- "$publish/$archive" "$output/archive/$archive"
mv -fT -- "$publish/$archive.sha256" "$output/archive/$archive.sha256"
mv -fT -- "$publish/impactguard.plg" "$output/impactguard.plg"
printf 'SHA-256 %s\n' "$digest"
