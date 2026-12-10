#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
scan_vulnerabilities=false
trust_key=
allow_unsigned=false
channel=dev
output=
usage() {
    printf '%s\n' 'Usage: bash scripts/test-unraid-package.sh [--channel dev|main] [--scan-vulnerabilities] [--trust-key PEM | --allow-unsigned] [output directory]' >&2
    exit 2
}
while (( $# )); do
    case $1 in
        --scan-vulnerabilities) scan_vulnerabilities=true ;;
        --channel)
            (( $# >= 2 )) && [[ $2 == dev || $2 == main ]] || usage
            channel=$2
            shift
            ;;
        --trust-key)
            if (( $# < 2 )) || [[ -n $trust_key || $allow_unsigned == true ]]; then usage; fi
            trust_key=$(realpath -e -- "$2")
            shift
            ;;
        --allow-unsigned) [[ -z $trust_key ]] || usage; allow_unsigned=true ;;
        -*) usage ;;
        *) [[ -z $output ]] || usage; output=$1 ;;
    esac
    shift
done
output=${output:-$root}

OPENSSL_CONF=/dev/null python3 - "$output" "$root" "$scan_vulnerabilities" "$trust_key" "$allow_unsigned" "$channel" <<'PY'
import base64
import hashlib
import json
import re
import struct
import subprocess
import sys
import tarfile
import tempfile
import xml.etree.ElementTree as xml
from configparser import ConfigParser
from pathlib import Path

output, root = map(Path, sys.argv[1:3])
sys.dont_write_bytecode = True
sys.path.insert(0, str(root / "scripts"))
from dev_release_metadata import RAW_BASE, render_notes

scan_vulnerabilities = sys.argv[3] == "true"
trust_key = sys.argv[4]
allow_unsigned = sys.argv[5] == "true"
channel = sys.argv[6]
base = f"{RAW_BASE}/{channel}"
web = "usr/local/emhttp/plugins/impactguard"
libexec = "usr/local/libexec/impactguard"
manifest_file = output / "impactguard.plg"
if not manifest_file.is_file() or manifest_file.is_symlink() or manifest_file.stat().st_size > 32768:
    raise SystemExit("Invalid manifest file")
installer = manifest_file.read_bytes()
manifest_signature = output / "impactguard.plg.sig"
signed = manifest_signature.exists() or manifest_signature.is_symlink()
if signed and not trust_key:
    raise SystemExit("An independently obtained --trust-key is required to verify this release")
if not signed and (trust_key or not allow_unsigned):
    raise SystemExit("The release manifest is unsigned. Use --allow-unsigned only for an expected checksum-backed build")
if b"<!DOCTYPE" in installer or re.search(rb"@@[A-Z0-9_]+@@", installer):
    raise SystemExit("Manifest contains unsupported XML declarations or unexpanded placeholders")

def verify_signature(payload, signature):
    if not signature.is_file() or signature.is_symlink() or signature.stat().st_size != 64:
        raise SystemExit(f"Invalid Ed25519 signature file for {payload.name}")
    result = subprocess.run([
        "openssl", "pkeyutl", "-verify", "-pubin", "-inkey", trust_key,
        "-rawin", "-sigfile", str(signature), "-in", str(payload),
    ], capture_output=True)
    if result.returncode != 0:
        raise SystemExit(f"Signature does not match the enrolled release key for {payload.name}")

if signed:
    if not Path(trust_key).is_file() or Path(trust_key).stat().st_size > 4096:
        raise SystemExit("Invalid trusted release key file")
    key = subprocess.run(["openssl", "pkey", "-pubin", "-in", trust_key, "-outform", "DER"], capture_output=True)
    if key.returncode != 0 or len(key.stdout) != 44 or key.stdout[:12] != bytes.fromhex("302a300506032b6570032100"):
        raise SystemExit("The trusted release key must be an Ed25519 public key")
    verify_signature(manifest_file, manifest_signature)

manifest = xml.fromstring(installer)
version = manifest.get("version", "")
if re.fullmatch(r"\d{4}\.\d{2}\.\d{2}\.\d{2}", version) is None:
    raise SystemExit("Manifest has an invalid version")
if manifest.tag != "PLUGIN" or any(
    manifest.get(key) != value
    for key, value in {
        "name": "impactguard",
        "launch": "ImpactGuard",
        "icon": "impactguard.png",
        "min": "7.2.9",
        "pluginURL": None if signed else f"{base}/impactguard.plg",
    }.items()
):
    raise SystemExit("Manifest identifies the wrong channel, system, or WebGUI entry")

archive_name = f"impactguard-{version}-x86_64-1.txz"
steps = manifest.findall("FILE")
if len(steps) != 4 or [step.get("Run") for step in steps] != ["/bin/bash", None, "/bin/bash", "/bin/bash"]:
    raise SystemExit("Manifest must check compatibility, fetch, activate, and remove in order")
if [step.get("Method") for step in steps] != [None, None, None, "remove"]:
    raise SystemExit("Manifest has incorrect lifecycle methods")
for step in (steps[0], steps[2], steps[3]):
    shell = step.findtext("INLINE", "")
    if not shell.strip():
        raise SystemExit("Missing manifest script")
    subprocess.run(["bash", "-n"], input=shell.encode(), check=True)

asset = steps[1]
if asset.get("Name") != f"/boot/config/plugins/impactguard/{archive_name}":
    raise SystemExit("Manifest payload cache is outside the plugin namespace")
archive_url = f"{base}/archive/{archive_name}"
if asset.findtext("URL") != archive_url:
    raise SystemExit("Manifest payload URL does not match the intended channel and version")
archive = output / "archive" / archive_name
with archive.open("rb") as stream:
    digest = hashlib.file_digest(stream, "sha256").hexdigest()
if asset.findtext("SHA256") != digest:
    raise SystemExit("Manifest does not match the archive SHA-256")
checksum = archive.with_name(f"{archive_name}.sha256")
if checksum.read_bytes() != f"{digest}  {archive_name}\n".encode():
    raise SystemExit("Published checksum does not match the archive")
archive_signature = checksum.with_suffix(".sha256.sig")
embedded_signature = b""
update_attribute = f' pluginURL="{base}/impactguard.plg"'.encode()
if signed:
    verify_signature(checksum, archive_signature)
    embedded_signature = base64.b64encode(archive_signature.read_bytes())
    update_attribute = b""
elif archive_signature.exists() or archive_signature.is_symlink():
    raise SystemExit("Unsigned manifest unexpectedly has a signed archive sidecar")
template = (root / "integrations/unraid7/impactguard.plg.in").read_bytes()
notes = render_notes(root, version, required=channel == "main" and not signed, channel=None if signed else channel)
package_label = b"ImpactGuard" if channel == "main" else b"ImpactGuard dev"
expected_installer = (template.replace(b"@@VERSION@@", version.encode())
                      .replace(b"@@SHA256@@", digest.encode())
                      .replace(b' pluginURL="@@UPDATE_URL@@"', update_attribute)
                      .replace(b"@@ARCHIVE_URL@@", archive_url.encode())
                      .replace(b"@@PACKAGE_LABEL@@", package_label)
                      .replace(b"@@ARCHIVE_SIG@@", embedded_signature)
                      .replace(b"@@TRUST_MODE@@", b"signed" if signed else b"unsigned")
                      .replace(b"@@RELEASE_NOTES@@", notes.encode()))
if installer != expected_installer:
    raise SystemExit("Packaged manifest differs from the reviewed installer template")

static = root / "internal/server/static"
native_sources = {
    "ImpactGuard.page", "ImpactGuardNavigation.page", "ImpactGuardDashboard.page",
    "api.php", "bridge.php", "native.php", "i18n.php", "dashboard.js", "README.md",
}
native_workers = {
    "scripts/impactguard-signal", "scripts/impactguard-notify", "scripts/impactguard-watch",
    "event/disks_mounted/impactguard", "event/unmounting_disks/impactguard", "event/docker_started/impactguard",
}
expected = {
    "install/slack-desc",
    f"{libexec}/impactguard",
    f"{libexec}/install-verified",
    f"{libexec}/index.html",
    f"{libexec}/LICENSE",
    f"{libexec}/version",
    f"{web}/images/impactguard.png",
}
expected.update(f"{web}/{member}" for member in native_sources | native_workers)
executable = {f"{libexec}/impactguard", f"{libexec}/install-verified"} | {f"{web}/{worker}" for worker in native_workers}
assets_dir = f"{web}/assets/{version}"
static_assets = {asset for asset in static.iterdir() if asset.suffix in {".js", ".css"}}
static_assets.update({static / "impactguard.svg", static / "navigation.css"})
locale_dir = static / "locales"
locale_manifest = locale_dir / "manifest.json"
locales = json.loads(locale_manifest.read_text(encoding="utf-8"))
english = locales.get("en_US") if isinstance(locales, dict) else None
if not isinstance(english, dict) or english.get("tag") != "en-US" or english.get("direction") != "ltr":
    raise SystemExit("Invalid default locale in the catalog manifest")
locale_assets = {locale_manifest}
for entry in locales.values():
    tag = entry.get("tag") if isinstance(entry, dict) else None
    if not isinstance(tag, str) or re.fullmatch(r"[a-z]{2,3}(?:-[A-Za-z0-9]{2,8}){0,3}", tag) is None or entry.get("direction") not in {"ltr", "rtl"}:
        raise SystemExit("Unexpected locale in the catalog manifest")
    locale_assets.add(locale_dir / f"{tag}.json")
if locale_assets != set(locale_dir.glob("*.json")) or any(not path.is_file() or path.is_symlink() for path in locale_assets):
    raise SystemExit("Packaged locale catalogs differ from the catalog manifest")
if locale_manifest.stat().st_size > 32768 or any(path.stat().st_size > 1048576 for path in locale_assets):
    raise SystemExit("A locale asset exceeds the native WebGUI reader limit")
static_assets.update(locale_assets)
expected.update(f"{assets_dir}/{asset.relative_to(static).as_posix()}" for asset in static_assets)
expected_directories = {web, f"{web}/images", f"{web}/assets", assets_dir, f"{assets_dir}/locales", libexec}
expected_directories.update(f"{web}/{parent.as_posix()}" for worker in native_workers for parent in Path(worker).parents if parent != Path("."))
with tarfile.open(archive, "r:xz") as package:
    seen_files, seen_dirs = set(), set()
    for member in package:
        name = member.name
        if member.uid != 0 or member.gid != 0:
            raise SystemExit(f"Unexpected archive owner for {name}")
        if member.isdir():
            if name not in expected_directories or name in seen_dirs or member.mode != 0o755:
                raise SystemExit(f"Unexpected directory or attributes for {name}")
            seen_dirs.add(name)
            continue
        if not member.isfile() or name not in expected or name in seen_files:
            raise SystemExit(f"Unexpected or duplicate package member {name}")
        mode = 0o755 if name in executable else 0o644
        if member.mode != mode:
            raise SystemExit(f"Unexpected archive permissions for {name}")
        seen_files.add(name)
    if seen_files != expected or seen_dirs != expected_directories:
        raise SystemExit("Package is missing expected files or directories")

    for name in sorted(native_sources | native_workers):
        source = (root / "integrations/unraid7/web" / name).read_bytes().replace(b"\r\n", b"\n")
        if package.extractfile(f"{web}/{name}").read() != source:
            raise SystemExit(f"Packaged {name} differs from the reviewed source")
    source_icon = (static / "impactguard.png").read_bytes()
    if not source_icon.startswith(b"\x89PNG\r\n\x1a\n") or package.extractfile(f"{web}/images/impactguard.png").read() != source_icon:
        raise SystemExit("Packaged Plugins tab icon differs from the source PNG")
    page = package.extractfile(f"{web}/ImpactGuard.page").read()
    header, separator, _ = page.partition(b"\n---\n")
    if not separator:
        raise SystemExit("Native page is missing the WebGUI header separator")
    metadata = ConfigParser(interpolation=None)
    metadata.read_string("[page]\n" + header.decode("utf-8"))
    if any(metadata["page"].get(key) != value for key, value in {
        "Menu": '"Tasks:85"', "Name": '"ImpactGuard"', "Code": '"e97b"', "Markdown": '"false"',
    }.items()):
        raise SystemExit("Native page does not register ImpactGuard in the WebGUI top-level navigation")
    page = package.extractfile(f"{web}/ImpactGuardNavigation.page").read()
    header, separator, _ = page.partition(b"\n---\n")
    if not separator:
        raise SystemExit("Navigation stylesheet hook is missing the WebGUI header separator")
    metadata.clear()
    metadata.read_string("[page]\n" + header.decode("utf-8"))
    if metadata["page"].get("Menu") != '"Buttons"' or metadata["page"].get("Link") != '"impactguard-navigation-assets"':
        raise SystemExit("Navigation stylesheet hook is missing from the global WebGUI layout")
    dashboard = package.extractfile(f"{web}/ImpactGuardDashboard.page").read()
    header, separator, _ = dashboard.partition(b"\n---\n")
    if not separator:
        raise SystemExit("Dashboard tile is missing the WebGUI header separator")
    metadata.clear()
    metadata.read_string("[page]\n" + header.decode("utf-8"))
    if metadata["page"].get("Menu") != '"Dashboard:0"':
        raise SystemExit("Dashboard tile is missing from the native tile hook")
    if metadata["page"].get("Markdown") != '"false"':
        raise SystemExit("Dashboard tile must bypass Markdown so the WebGUI can evaluate its PHP")
    for asset in sorted(static_assets):
        relative = asset.relative_to(static).as_posix()
        if package.extractfile(f"{assets_dir}/{relative}").read() != asset.read_bytes():
            raise SystemExit(f"Packaged asset {relative} differs from the reviewed source")
    if package.extractfile(f"{libexec}/index.html").read() != (static / "index.html").read_bytes():
        raise SystemExit("Packaged browser document differs from the reviewed source")
    helper = package.extractfile(f"{libexec}/install-verified").read()
    if helper != (root / "integrations/unraid7/install-verified.sh").read_bytes():
        raise SystemExit("Packaged verified install helper differs from the reviewed source")
    subprocess.run(["bash", "-n"], input=helper, check=True)
    packaged_license = package.extractfile(f"{libexec}/LICENSE").read()
    repository_license = (root / "LICENSE").read_bytes().replace(b"\r\n", b"\n")
    if packaged_license != repository_license:
        raise SystemExit("Packaged license differs from repository license")
    if package.extractfile(f"{libexec}/version").read() != f"{version}\n".encode():
        raise SystemExit("Installed version marker does not match the manifest version")

    binary = package.extractfile(f"{libexec}/impactguard").read()
    if binary[:6] != b"\x7fELF\x02\x01" or struct.unpack_from("<H", binary, 18)[0] != 62:
        raise SystemExit("Packaged binary must be Linux ELF64 little-endian x86-64")
    table_offset = struct.unpack_from("<Q", binary, 32)[0]
    entry_size, count = struct.unpack_from("<HH", binary, 54)
    if any(struct.unpack_from("<I", binary, table_offset + i * entry_size)[0] == 3 for i in range(count)):
        raise SystemExit("Packaged binary requires a dynamic ELF interpreter")

with tempfile.TemporaryDirectory(prefix="impactguard-package-check-") as work:
    rebuilt = Path(work) / "impactguard"
    builder = ["bash", str(root / "scripts/build-unraid-binary.sh")]
    subprocess.run([*builder, str(rebuilt)], check=True)
    if binary != rebuilt.read_bytes():
        raise SystemExit("Packaged binary differs from the reviewed Go source build")
    for command in ("serve", "collect-docker"):
        result = subprocess.run([str(rebuilt), command, "-help"], capture_output=True, timeout=5)
        if result.returncode == 0 or b"available in the local development build" not in result.stderr:
            raise SystemExit(f"Packaged binary unexpectedly exposes the development {command} entry point")
    if scan_vulnerabilities:
        packaged = Path(work) / "packaged-impactguard"
        packaged.write_bytes(binary)
        subprocess.run([*builder, "--scan-vulnerabilities", str(packaged)], check=True)

trust = "independent Ed25519 signatures" if signed else "explicit unsigned compatibility mode"
print(f"Verified {archive_name}, SHA-256 {digest}, {trust}, manifest lifecycle, and packaged source")
PY
