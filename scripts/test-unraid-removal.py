import fcntl
import hashlib
import os
import shlex
import subprocess
import tempfile
import unittest
import xml.etree.ElementTree as xml
from pathlib import Path


template = Path(__file__).resolve().parent.parent / "integrations/unraid7/impactguard.plg.in"
manifest = xml.parse(template).getroot()
removal = manifest.findtext("FILE[@Method='remove']/INLINE")
activation = manifest.findall("FILE")[2].findtext("INLINE")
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
        self.watch = self.root / "impactguard-watch"
        self.watcher_log = self.root / "watcher-called"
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
                "snapshot.json", "capture-generations.json", "docker.json", "libvirt.json", "storage.json",
                "host-watch.lock", "host-watch.stop", "host-activity.json", "native-mount-event", "native-docker-event",
                "unraid-api.key",
            )
        ]
        self.unrelated = [self.runtime / "unrelated", self.cache / "unrelated", self.cache / "notifications.cfg"]
        for path in self.owned + self.unrelated:
            path.write_text("fixture\n")

    def run_removal(self, registered_version=version):
        script = (removal.replace("@@VERSION@@", registered_version)
                  .replace("/boot/config/plugins/impactguard", shlex.quote(str(self.cache)))
                  .replace("/run/impactguard", shlex.quote(str(self.runtime)))
                  .replace("/var/lib/pkgtools/packages", shlex.quote(str(self.records)))
                  .replace("/sbin/removepkg", shlex.quote(str(self.stub)))
                  .replace("/usr/local/emhttp/plugins/impactguard/scripts/impactguard-watch", shlex.quote(str(self.watch)))
                  .replace("0:0:700", f"{os.geteuid()}:{os.getegid()}:700")
                  .replace("flock -x -w 30 9", "flock -x -w 0.1 9"))
        return subprocess.run(["bash"], input=script, text=True, capture_output=True,
                              env={**os.environ, "IMPACTGUARD_REMOVAL_LOG": str(self.called),
                                   "IMPACTGUARD_WATCH_LOG": str(self.watcher_log)})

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

    def test_waits_for_watcher_stop_before_removing_package(self):
        (self.records / package_name(version)).touch()
        self.watch.write_text('#!/bin/bash\n[[ "$1" == stop ]] || exit 2\nprintf "stopped\n" > "$IMPACTGUARD_WATCH_LOG"\n')
        self.watch.chmod(0o700)
        self.stub.write_text('#!/bin/bash\n[[ -f "$IMPACTGUARD_WATCH_LOG" ]] || exit 1\nprintf "%s\n" "$1" >> "$IMPACTGUARD_REMOVAL_LOG"\n')
        self.assert_cleaned(self.run_removal(), version)
        self.assertEqual(self.watcher_log.read_text(), "stopped\n")

    def test_failed_watcher_stop_preserves_package_and_runtime(self):
        (self.records / package_name(version)).touch()
        self.watch.write_text('#!/bin/bash\nexit 1\n')
        self.watch.chmod(0o700)
        result = self.run_removal()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("could not stop the inventory watcher", result.stderr)
        self.assertFalse(self.called.exists())
        self.assertTrue(all(file.exists() for file in self.owned))

    def test_active_capture_does_not_stop_the_installed_watcher(self):
        (self.records / package_name(version)).touch()
        self.watch.write_text('#!/bin/bash\nprintf "called\n" > "$IMPACTGUARD_WATCH_LOG"\n')
        self.watch.chmod(0o700)
        with (self.runtime / "capture.lock").open("w") as lock:
            fcntl.flock(lock.fileno(), fcntl.LOCK_EX)
            result = self.run_removal()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("active ImpactGuard collection", result.stderr)
        self.assertFalse(self.watcher_log.exists())
        self.assertFalse(self.called.exists())
        self.assertTrue(all(file.exists() for file in self.owned))


class ActivationTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory(prefix="impactguard-activation-check-")
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        self.cache = self.root / "cache"
        self.records = self.root / "records"
        self.runtime = self.root / "runtime"
        self.cache.mkdir()
        self.records.mkdir()
        self.runtime.mkdir(mode=0o700)
        self.lock = self.runtime / "capture.lock"
        self.lock.touch(mode=0o600)
        self.current = self.cache / (package_name(version) + ".txz")
        self.current.write_text("new package fixture")
        self.previous = self.cache / (package_name(prior_version) + ".txz")
        self.previous.write_text("previous package fixture")
        self.previous.with_suffix(".txz.sha256").write_text(hashlib.sha256(self.previous.read_bytes()).hexdigest() + "\n")
        (self.records / package_name(prior_version)).touch()
        self.binary = self.root / "impactguard"
        self.binary.write_text("synthetic executable")
        self.binary.chmod(0o700)
        self.page = self.root / "ImpactGuard.page"
        self.page.touch()
        self.log = self.root / "steps"
        self.active = self.root / "active"
        self.active.write_text(str(self.previous))
        self.watch = self.root / "impactguard-watch"
        self.watch.write_text('#!/bin/bash\nprintf "%s\n" "$1" >> "$IG_FIXTURE_LOG"\n'
                              'if flock -n "$IG_CAPTURE_LOCK" true; then exit 2; fi\n'
                              'if [[ "$1" == stop ]]; then [[ "$IG_FAIL_STOP" != 1 ]]; exit; fi\n'
                              '[[ $(cat "$IG_ACTIVE") != "$IG_CURRENT" || "$IG_FAIL_START" != 1 ]]\n')
        self.watch.chmod(0o700)
        self.upgrade = self.root / "upgradepkg"
        self.upgrade.write_text('#!/bin/bash\narchive=${@: -1}\n'
                                'printf "%s\n" "${archive##*/}" >> "$IG_FIXTURE_LOG"\n'
                                'if [[ "$archive" == "$IG_CURRENT" && "$IG_FAIL_INSTALL" == 1 ]]; then exit 1; fi\n'
                                'printf "%s" "$archive" > "$IG_ACTIVE"\n')
        self.upgrade.chmod(0o700)

    def run_activation(self, fail_stop=False, fail_install=False, fail_start=False):
        script = (activation.replace("@@VERSION@@", version)
                  .replace("@@SHA256@@", hashlib.sha256(self.current.read_bytes()).hexdigest())
                  .replace("/boot/config/plugins/impactguard", shlex.quote(str(self.cache)))
                  .replace("/run/impactguard", shlex.quote(str(self.runtime)))
                  .replace("/var/lib/pkgtools/packages", shlex.quote(str(self.records)))
                  .replace("/usr/local/emhttp/plugins/impactguard/scripts/impactguard-watch", shlex.quote(str(self.watch)))
                  .replace("/usr/local/emhttp/plugins/impactguard/ImpactGuard.page", shlex.quote(str(self.page)))
                  .replace("/usr/local/libexec/impactguard/impactguard", shlex.quote(str(self.binary)))
                  .replace("/sbin/upgradepkg", shlex.quote(str(self.upgrade)))
                  .replace("/sbin/removepkg", "false")
                  .replace("0:0:700", f"{os.geteuid()}:{os.getegid()}:700")
                  .replace("0:600:0", f"{os.geteuid()}:600:0")
                  .replace("flock -x -w 5 9", "flock -x -w 0.1 9"))
        return subprocess.run(["bash"], input=script, text=True, capture_output=True, env={
            **os.environ, "IG_FIXTURE_LOG": str(self.log), "IG_CURRENT": str(self.current),
            "IG_FAIL_STOP": str(int(fail_stop)), "IG_FAIL_INSTALL": str(int(fail_install)),
            "IG_FAIL_START": str(int(fail_start)), "IG_ACTIVE": str(self.active),
            "IG_CAPTURE_LOCK": str(self.lock),
        })

    def test_upgrade_restarts_only_after_installation(self):
        result = self.run_activation()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.log.read_text().splitlines(), ["stop", self.current.name, "start"])

    def test_failed_upgrade_restores_previous_watcher(self):
        result = self.run_activation(fail_install=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Restored the previous ImpactGuard package", result.stdout)
        self.assertEqual(self.log.read_text().splitlines(), ["stop", self.current.name, self.previous.name, "start"])

    def test_failed_readiness_rolls_back_before_committing_new_checksum(self):
        result = self.run_activation(fail_start=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Restored the previous ImpactGuard package", result.stdout)
        self.assertEqual(self.log.read_text().splitlines(),
                         ["stop", self.current.name, "start", "stop", self.previous.name, "start"])
        self.assertEqual(self.active.read_text(), str(self.previous))
        self.assertFalse(self.current.with_suffix(".txz.sha256").exists())

    def test_active_capture_prevents_replacement_and_preserves_current_watcher(self):
        with self.lock.open("r") as lock:
            fcntl.flock(lock.fileno(), fcntl.LOCK_EX)
            result = self.run_activation()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("active ImpactGuard collection", result.stderr)
        self.assertEqual(self.active.read_text(), str(self.previous))
        self.assertFalse(self.log.exists())
        self.assertEqual(self.run_activation().returncode, 0)

    def test_failed_stop_prevents_installation(self):
        result = self.run_activation(fail_stop=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("could not stop the previous inventory watcher", result.stderr)
        self.assertEqual(self.log.read_text().splitlines(), ["stop"])


if __name__ == "__main__":
    unittest.main()
