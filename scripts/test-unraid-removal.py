import os
import shlex
import subprocess
import tempfile
import unittest
import xml.etree.ElementTree as xml
from pathlib import Path


template = Path(__file__).resolve().parent.parent / "integrations/unraid7/impactguard.plg.in"
removal = xml.parse(template).getroot().findtext("FILE[@Method='remove']/INLINE")
version = "2026.12.08.17"
prior_version = "2026.12.08.16"


def package_name(version):
    return f"impactguard-{version}-x86_64-1"


class RemovalTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory(prefix="impactguard-removal-check-")
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        self.cache = self.root / "cache"
        self.runtime = self.root / "runtime"
        self.records = self.root / "packages"
        self.stub = self.root / "removepkg"
        self.called = self.root / "removepkg-called"
        self.cache.mkdir()
        self.runtime.mkdir(mode=0o700)
        self.records.mkdir()
        self.stub.write_text('#!/bin/bash\nprintf "%s\\n" "$1" >> "$IMPACTGUARD_REMOVAL_LOG"\n')
        self.stub.chmod(0o700)
        self.archive = self.cache / f"{package_name(prior_version)}.txz"
        self.checksum = self.archive.with_suffix(".txz.sha256")
        self.owned = [self.archive, self.checksum] + [
            self.runtime / name for name in (
                "snapshot.json", "capture-generations.json", "docker.json", "libvirt.json", "storage.json"
            )
        ]
        self.unrelated = [self.runtime / "unrelated", self.cache / "unrelated"]
        for path in self.owned + self.unrelated:
            path.write_text("fixture\n")

    def run_removal(self, registered_version=version):
        script = (removal.replace("@@VERSION@@", registered_version)
                  .replace("/boot/config/plugins/impactguard", shlex.quote(str(self.cache)))
                  .replace("/run/impactguard", shlex.quote(str(self.runtime)))
                  .replace("/var/lib/pkgtools/packages", shlex.quote(str(self.records)))
                  .replace("/sbin/removepkg", shlex.quote(str(self.stub)))
                  .replace("0:0:700", f"{os.geteuid()}:{os.getegid()}:700"))
        return subprocess.run(["bash"], input=script, text=True, capture_output=True,
                              env={**os.environ, "IMPACTGUARD_REMOVAL_LOG": str(self.called)})

    def assert_cleaned(self, result, installed_version=None):
        self.assertEqual(result.returncode, 0, result.stderr)
        if installed_version is not None:
            self.assertEqual(self.called.read_text(), package_name(installed_version) + "\n")
        else:
            self.assertFalse(self.called.exists())
        for path in self.owned + [self.runtime / "capture.lock"]:
            self.assertFalse(path.exists(), path)
        for path in self.unrelated:
            self.assertTrue(path.is_file(), path)

    def assert_preserved(self, result):
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("conflicting package records", result.stderr)
        self.assertFalse(self.called.exists())
        self.assertFalse((self.runtime / "capture.lock").exists())
        for path in self.owned + self.unrelated:
            self.assertEqual(path.read_text(), "fixture\n", path)

    def test_matching_record(self):
        (self.records / package_name(version)).touch()
        self.assert_cleaned(self.run_removal(), version)

    def test_absent_record(self):
        self.assert_cleaned(self.run_removal())

    def test_mismatch_preserves_state_until_manifest_is_restored(self):
        (self.records / package_name(prior_version)).touch()
        self.assert_preserved(self.run_removal())
        self.assert_cleaned(self.run_removal(prior_version), prior_version)

    def test_multiple_records(self):
        (self.records / package_name(version)).touch()
        (self.records / package_name(prior_version)).touch()
        self.assert_preserved(self.run_removal())

    def test_unsafe_record(self):
        (self.records / package_name(version)).symlink_to(self.root / "missing")
        self.assert_preserved(self.run_removal())


if __name__ == "__main__":
    unittest.main()
