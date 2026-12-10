"""Resolve ImpactGuard package versions and render the curated Unraid change log."""

import argparse
import datetime as dt
from html import escape
from pathlib import Path
import re
import xml.etree.ElementTree as xml


ROOT = Path(__file__).resolve().parent.parent
VERSION = r"[0-9]{4}(?:\.[0-9]{2}){3}"
ARCHIVE = re.compile(rf"impactguard-({VERSION})-x86_64-1\.txz")
RAW_BASE = "https://raw.githubusercontent.com/alexphillips-dev/ImpactGuard"
CHANNEL_TITLES = {"dev": "dev preview", "main": "stable release"}
DEV_URL = f"{RAW_BASE}/dev/impactguard.plg"
MAX_CHANGES_BYTES = 8192
MAX_NOTE_BYTES = 4096


def archive_versions(directory):
    for path in (directory / "archive").glob("impactguard-*-x86_64-1.txz"):
        match = ARCHIVE.fullmatch(path.name)
        if match:
            yield match[1]


def latest_version(root, output):
    versions = []
    for directory in {root, output}:
        versions.extend(archive_versions(directory))
        manifest = directory / "impactguard.plg"
        if manifest.exists():
            version = xml.parse(manifest).getroot().get("version", "")
            if not re.fullmatch(VERSION, version):
                raise ValueError(f"Invalid existing manifest version in {manifest}")
            versions.append(version)
    return max(versions, default="")


def next_version(root, output, day):
    date = day.strftime("%Y.%m.%d")
    previous = latest_version(root, output)
    if previous and previous[:-3] > date:
        raise ValueError(f"Latest package version {previous} is dated after the current UTC day")
    sequence = int(previous[-2:]) + 1 if previous.startswith(date + ".") else 1
    if sequence > 99:
        raise ValueError(f"Package versions support 99 releases per UTC day ({date})")
    return f"{date}.{sequence:02d}"


def require_stock_destination(root, output, version, channel):
    manifest = output / "impactguard.plg"
    signature = output / "impactguard.plg.sig"
    if signature.exists() or signature.is_symlink() or (
        manifest.exists() and xml.parse(manifest).getroot().get("pluginURL") != f"{RAW_BASE}/{channel}/impactguard.plg"
    ):
        raise ValueError(f"The {channel} builder cannot replace an independently signed or different-channel manifest")
    previous = latest_version(root, output)
    if previous and version <= previous:
        raise ValueError(f"Package version {version} must be greater than {previous}")


def note_body(root, version, required=False, channel=None):
    relative = f"docs/releases/{version}.md"
    path = root / relative
    if not path.exists() and not required:
        return None
    if not path.is_file() or path.is_symlink() or path.stat().st_size > MAX_NOTE_BYTES:
        raise ValueError(f"Write a curated release note in {relative}")
    title, _, body = path.read_text(encoding="utf-8").strip().partition("\n")
    body = body.strip()
    labels = (CHANNEL_TITLES[channel],) if channel else CHANNEL_TITLES.values()
    if title not in {f"# ImpactGuard {version} {label}" for label in labels} or not body:
        raise ValueError(f"Release note title or body is invalid in {relative}")
    if re.search(r"[\x00-\x08\x0b\x0c\x0e-\x1f\ufffe\uffff]|@@[A-Z0-9_]+@@", body) or re.search(
        rf"^###[ \t]+{VERSION}[ \t]*$", body, re.MULTILINE
    ):
        raise ValueError(f"Release note contains reserved manifest content in {relative}")
    return body


def render_notes(root, version, required=False, channel=None):
    body = note_body(root, version, required, channel)
    if body is None:
        return f"### {version}\n- Development preview of the read-only ImpactGuard WebGUI plugin."
    if required:
        changelog = (root / "CHANGELOG.md").read_text(encoding="utf-8")
        sections = re.split(r"^## ", changelog, maxsplit=2, flags=re.MULTILINE)
        latest = sections[1] if len(sections) > 1 else ""
        relative = f"docs/releases/{version}.md"
        if not latest.startswith(f"{version} — ") or f"]({relative})" not in latest:
            raise ValueError(f"Add the version and a link to {relative} at the top of CHANGELOG.md")
    rendered = escape(f"### {version}\n{body}", quote=False)
    for previous in sorted({v for v in archive_versions(root) if v < version}, reverse=True):
        previous_body = note_body(root, previous)
        if previous_body is None:
            continue
        entry = escape(f"\n\n### {previous}\n{previous_body}", quote=False)
        if len((rendered + entry).encode()) > MAX_CHANGES_BYTES:
            break
        rendered += entry
    if len(rendered.encode()) > MAX_CHANGES_BYTES:
        raise ValueError(f"Release notes for {version} exceed the manifest limit")
    return rendered


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    version_parser = sub.add_parser("next")
    version_parser.add_argument("output", type=Path)
    check_parser = sub.add_parser("check-stock")
    check_parser.add_argument("output", type=Path)
    check_parser.add_argument("version")
    check_parser.add_argument("channel", choices=CHANNEL_TITLES)
    note_parser = sub.add_parser("notes")
    note_parser.add_argument("version")
    note_parser.add_argument("--required", action="store_true")
    note_parser.add_argument("--channel", choices=CHANNEL_TITLES)
    args = parser.parse_args()
    try:
        if args.action == "next":
            print(next_version(ROOT, args.output.resolve(), dt.datetime.now(dt.timezone.utc).date()))
        elif not re.fullmatch(VERSION, args.version):
            raise ValueError("Invalid package version")
        elif args.action == "check-stock":
            require_stock_destination(ROOT, args.output.resolve(), args.version, args.channel)
        else:
            print(render_notes(ROOT, args.version, args.required, args.channel))
    except (OSError, ValueError, xml.ParseError) as err:
        parser.exit(2, f"{err}\n")


if __name__ == "__main__":
    main()
