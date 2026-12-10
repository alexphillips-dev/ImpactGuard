import datetime as dt
from pathlib import Path
import tempfile
import unittest
import xml.etree.ElementTree as xml

from dev_release_metadata import DEV_URL, RAW_BASE, next_version, render_notes, require_stock_destination


class DevReleaseMetadata(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        (self.root / "archive").mkdir()
        (self.root / "docs/releases").mkdir(parents=True)

    def manifest(self, version, update_url=DEV_URL):
        attrs = {"version": version}
        if update_url:
            attrs["pluginURL"] = update_url
        xml.ElementTree(xml.Element("PLUGIN", attrs)).write(self.root / "impactguard.plg")

    def artifact(self, version):
        (self.root / "archive" / f"impactguard-{version}-x86_64-1.txz").touch()

    def note(self, version, body, changelog=False, label="dev preview"):
        relative = f"docs/releases/{version}.md"
        (self.root / relative).write_text(f"# ImpactGuard {version} {label}\n\n{body}\n", encoding="utf-8")
        if changelog:
            (self.root / "CHANGELOG.md").write_text(
                f"# Changelog\n\n## {version} — Dev changes\n\n[Release notes]({relative})\n", encoding="utf-8"
            )

    def test_same_day_respects_manifest_and_archive_and_next_day_restarts(self):
        self.manifest("2026.12.08.39")
        self.artifact("2026.12.08.41")
        self.note("2026.12.08.42", "Reserved note without a published artifact.")
        self.assertEqual(next_version(self.root, self.root, dt.date(2026, 12, 8)), "2026.12.08.42")
        self.assertEqual(next_version(self.root, self.root, dt.date(2026, 12, 9)), "2026.12.09.01")

    def test_version_does_not_roll_back_or_overflow(self):
        self.manifest("2026.12.08.99")
        with self.assertRaisesRegex(ValueError, "after the current UTC day"):
            next_version(self.root, self.root, dt.date(2026, 12, 7))
        with self.assertRaisesRegex(ValueError, "99 releases"):
            next_version(self.root, self.root, dt.date(2026, 12, 8))
        with self.assertRaisesRegex(ValueError, "must be greater"):
            require_stock_destination(self.root, self.root, "2026.12.08.98", "dev")

    def test_stock_dev_cannot_overwrite_signed_destination(self):
        self.manifest("2026.12.08.39", update_url=None)
        with self.assertRaisesRegex(ValueError, "independently signed"):
            require_stock_destination(self.root, self.root, "2026.12.08.40", "dev")
        self.manifest("2026.12.08.39")
        (self.root / "impactguard.plg.sig").touch()
        with self.assertRaisesRegex(ValueError, "independently signed"):
            require_stock_destination(self.root, self.root, "2026.12.08.40", "dev")

    def test_stock_channels_cannot_replace_each_other(self):
        self.manifest("2026.12.08.39")
        with self.assertRaisesRegex(ValueError, "different-channel"):
            require_stock_destination(self.root, self.root, "2026.12.08.40", "main")
        self.manifest("2026.12.08.39", f"{RAW_BASE}/main/impactguard.plg")
        with self.assertRaisesRegex(ValueError, "different-channel"):
            require_stock_destination(self.root, self.root, "2026.12.08.40", "dev")
        require_stock_destination(self.root, self.root, "2026.12.08.40", "main")

    def test_stable_notes_share_history_and_require_correct_channel(self):
        self.artifact("2026.12.08.39")
        self.note("2026.12.08.39", "- Dev changes.")
        version = "2026.12.08.40"
        self.note(version, "- First stable release.", changelog=True, label="stable release")
        text = render_notes(self.root, version, True, "main")
        self.assertIn(f"### {version}\n- First stable release.", text)
        self.assertIn("### 2026.12.08.39\n- Dev changes.", text)
        with self.assertRaisesRegex(ValueError, "title or body"):
            render_notes(self.root, version, True, "dev")

    def test_curated_markdown_survives_xml_with_latest_first_archive_history(self):
        older = "2026.12.08.38"
        new = "2026.12.08.40"
        self.artifact(older)
        self.note(older, "- Published older change.")
        self.note("2026.12.08.39", "Unpublished draft must not be embedded.")
        self.note(new, "- Keep paths such as `x & y` and `<folder>` visible.", changelog=True)
        parsed = xml.fromstring(f"<CHANGES>{render_notes(self.root, new, True)}</CHANGES>")
        self.assertEqual(parsed.text, f"### {new}\n- Keep paths such as `x & y` and `<folder>` visible.\n\n"
                                     f"### {older}\n- Published older change.")

    def test_missing_and_invalid_curated_notes_reject_publication(self):
        version = "2026.12.08.40"
        with self.assertRaisesRegex(ValueError, "curated release note"):
            render_notes(self.root, version, True)
        self.note(version, "### 2026.12.08.41\n- Duplicate manifest version heading.", changelog=True)
        with self.assertRaisesRegex(ValueError, "reserved manifest content"):
            render_notes(self.root, version, True)
        self.note(version, "- Valid note.")
        (self.root / "CHANGELOG.md").write_text("# Changelog\n", encoding="utf-8")
        with self.assertRaisesRegex(ValueError, "CHANGELOG.md"):
            render_notes(self.root, version, True)


if __name__ == "__main__":
    unittest.main()
