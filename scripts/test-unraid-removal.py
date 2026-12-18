import base64
import fcntl
import hashlib
import os
import select
import shlex
import subprocess
import tarfile
import tempfile
import unittest
import xml.etree.ElementTree as xml
from pathlib import Path


template = Path(__file__).resolve().parent.parent / "integrations/unraid7/impactguard.plg.in"
helper = template.with_name("install-verified.sh")
manifest = xml.parse(template).getroot()
removal = manifest.findtext("FILE[@Method='remove']/INLINE")
activation = manifest.findall("FILE")[2].findtext("INLINE")
version = "2026.12.08.17"
prior_version = "2026.12.08.16"


def package_name(version):
    return f"impactguard-{version}-x86_64-1"


def generate_key(private, public):
    subprocess.run(["openssl", "genpkey", "-algorithm", "ED25519", "-out", private], check=True)
    subprocess.run(["openssl", "pkey", "-in", private, "-pubout", "-out", public], check=True)


def sign(private, payload, signature):
    subprocess.run(["openssl", "pkeyutl", "-sign", "-inkey", private, "-rawin", "-in", payload, "-out", signature], check=True)


class RemovalTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory(prefix="impactguard-removal-check-")
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        self.cache = self.root / "cache"
        self.runtime = self.root / "runtime"
        self.records = self.root / "packages"
        self.stub = self.root / "removepkg"
        web = self.root / "web"
        library = self.root / "library"
        self.watch = web / "scripts" / "impactguard-watch"
        self.watch.parent.mkdir(parents=True)
        self.binary = library / "impactguard"
        library.mkdir()
        self.binary.write_text("synthetic executable")
        self.binary.chmod(0o700)
        self.page = web / "ImpactGuard.page"
        self.page.touch()
        self.asset = web / "fixture.js"
        self.asset.write_text("synthetic asset")
        self.watcher_log = self.root / "watcher-called"
        self.called = self.root / "removepkg-called"
        self.cache.mkdir()
        self.runtime.mkdir(mode=0o700)
        self.history = self.runtime / "history"
        self.history.mkdir(mode=0o700)
        self.records.mkdir()
        self.stub.write_text('#!/bin/bash\nprintf "%s\\n" "$1" >> "$IMPACTGUARD_REMOVAL_LOG"\n')
        self.stub.chmod(0o700)
        self.archive = self.cache / f"{package_name(prior_version)}.txz"
        self.checksum = self.archive.with_suffix(".txz.sha256")
        self.owned = [self.archive, self.checksum, self.checksum.with_suffix(".sha256.sig")] + [
            self.runtime / name for name in (
                "snapshot.json", "capture-generations.json", "docker.json", "libvirt.json", "storage.json",
                "host-watch.lock", "host-watch.stop", "host-activity.json", "native-mount-event", "native-docker-event",
                "unraid-api.key", "storage-observation.json", ".capture-task-0123456789abc", ".capture-task-write-aBcDe1",
                ".capture-1234", ".web-capture-1.lock", ".web-read-6.lock",
            )
        ] + [self.history / ".impactguard-snapshot.pending", self.history / f"snapshot-{'a' * 64}.json"]
        self.unrelated = [self.runtime / "unrelated", self.cache / "unrelated", self.cache / "notifications.cfg",
                          self.cache / "release-trust.pem", self.cache / "release-rollback.pem",
                          self.runtime / ".web-read-7.lock", self.runtime / ".capture-unrelated",
                          self.history / ".snapshot-user-file"]
        for path in self.owned + self.unrelated:
            path.write_text("" if path.name.startswith(".web-") else "fixture\n")
            path.chmod(0o600)
        self.fixtures = {path: path.read_bytes() for path in self.owned + self.unrelated}

    def run_removal(self, registered_version=version):
        script = (removal.replace("@@VERSION@@", registered_version)
                  .replace("/boot/config/plugins/impactguard", shlex.quote(str(self.cache)))
                  .replace("/run/impactguard", shlex.quote(str(self.runtime)))
                  .replace("/var/lib/pkgtools/packages", shlex.quote(str(self.records)))
                  .replace("/sbin/removepkg", shlex.quote(str(self.stub)))
                  .replace("/usr/local/emhttp/plugins/impactguard/scripts/impactguard-watch", shlex.quote(str(self.watch)))
                  .replace("/usr/local/emhttp/plugins/impactguard/ImpactGuard.page", shlex.quote(str(self.page)))
                  .replace("/usr/local/libexec/impactguard/impactguard", shlex.quote(str(self.binary)))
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
            self.assertEqual(path.read_bytes(), self.fixtures[path], path)

    def test_matching_record(self):
        (self.records / package_name(version)).touch()
        self.assert_cleaned(self.run_removal(), version)

    def test_matching_record_without_stop_script_preserves_active_watcher(self):
        record = self.records / package_name(version)
        record.touch()
        self.assertFalse(self.watch.exists())
        with (self.runtime / 'host-watch.lock').open('r') as lock:
            fcntl.flock(lock.fileno(), fcntl.LOCK_EX)
            result = self.run_removal()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('watcher is running but its stop script is missing', result.stderr)
        self.assertFalse(self.called.exists())
        self.assertTrue(record.is_file())
        for path in self.owned + self.unrelated:
            self.assertEqual(path.read_bytes(), self.fixtures[path], path)

    def remove_fixture_payload(self):
        self.binary.unlink()
        self.page.unlink()
        self.asset.unlink()

    def test_absent_record(self):
        self.remove_fixture_payload()
        self.assert_cleaned(self.run_removal())

    def test_absent_record_with_installed_files_preserves_state(self):
        self.watch.write_text('#!/bin/bash\nprintf "called\\n" > "$IMPACTGUARD_WATCH_LOG"\n')
        self.watch.chmod(0o700)
        result = self.run_removal()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('package record is missing while installed files remain', result.stderr)
        self.assertFalse(self.called.exists())
        self.assertFalse(self.watcher_log.exists())
        self.assertFalse((self.runtime / 'capture.lock').exists())
        self.assertTrue(all(path.is_file() for path in [self.binary, self.page, self.asset, self.watch]))
        for path in self.owned + self.unrelated:
            self.assertEqual(path.read_bytes(), self.fixtures[path], path)

    def test_absent_record_with_active_watcher_preserves_state(self):
        self.remove_fixture_payload()
        with (self.runtime / 'host-watch.lock').open('r') as lock:
            fcntl.flock(lock.fileno(), fcntl.LOCK_EX)
            result = self.run_removal()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('package record is missing while the inventory watcher is running', result.stderr)
        self.assertFalse(self.called.exists())
        for path in self.owned + self.unrelated:
            self.assertEqual(path.read_bytes(), self.fixtures[path], path)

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

    def test_failed_removal_restarts_unchanged_installation(self):
        (self.records / package_name(version)).touch()
        self.watch.write_text('#!/bin/bash\nprintf "%s\\n" "$1" >> "$IMPACTGUARD_WATCH_LOG"\n')
        self.watch.chmod(0o700)
        self.stub.write_text("#!/bin/bash\nexit 1\n")
        result = self.run_removal()
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.watcher_log.read_text().splitlines(), ["stop", "start"])
        self.assertIn("intact installed package", result.stdout)
        self.assertTrue(self.asset.is_file())
        self.assertTrue(all(file.exists() for file in self.owned + self.unrelated))

    def test_failed_removal_does_not_run_partial_installation(self):
        (self.records / package_name(version)).touch()
        self.watch.write_text('#!/bin/bash\nprintf "%s\\n" "$1" >> "$IMPACTGUARD_WATCH_LOG"\n')
        self.watch.chmod(0o700)
        self.stub.write_text(f"#!/bin/bash\nrm -- {shlex.quote(str(self.asset))}\nexit 1\n")
        result = self.run_removal()
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.watcher_log.read_text().splitlines(), ["stop"])
        self.assertIn("could not recover the watcher", result.stderr)
        self.assertTrue(all(file.exists() for file in self.owned + self.unrelated))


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
        self.current_fixture = self.current.read_bytes()
        self.previous = self.cache / (package_name(prior_version) + ".txz")
        self.previous.write_text("previous package fixture")
        self.previous.with_suffix(".txz.sha256").write_text(hashlib.sha256(self.previous.read_bytes()).hexdigest() + "\n")
        (self.records / package_name(prior_version)).touch()
        library = self.root / "library"
        library.mkdir()
        library.chmod(0o755)
        self.binary = library / "impactguard"
        self.binary.write_text('#!/bin/bash\nset -eu\n[[ "$#" == 1 && "$1" == web-worker-check ]]\n'
                               '[[ ! -e /proc/self/fd/8 && ! -e /proc/self/fd/9 ]]\n'
                               'if flock -n "$IG_CAPTURE_LOCK" true; then exit 2; fi\n'
                               'printf "probe\\n" >> "$IG_FIXTURE_LOG"\n'
                               '[[ "$IG_FAIL_PROBE" != 1 ]]\n')
        self.binary.chmod(0o755)
        web = self.root / "web"
        web.mkdir()
        self.page = web / "ImpactGuard.page"
        self.page.touch()
        self.log = self.root / "steps"
        self.active = self.root / "active"
        self.active.write_text(self.previous.name)
        self.legacy = web / "impactguard-capture"
        self.legacy.touch(mode=0o700)
        self.watch = web / "impactguard-watch"
        self.watch.write_text('#!/bin/bash\nprintf "%s\n" "$1" >> "$IG_FIXTURE_LOG"\n'
                              'if flock -n "$IG_CAPTURE_LOCK" true; then exit 2; fi\n'
                              'if [[ "$1" == stop ]]; then [[ "$IG_FAIL_STOP" != 1 ]]; exit; fi\n'
                              '[[ $(cat "$IG_ACTIVE") != "${IG_CURRENT##*/}" || "$IG_FAIL_START" != 1 ]]\n')
        self.watch.chmod(0o700)
        self.upgrade = self.root / "upgradepkg"
        self.upgrade.write_text('#!/bin/bash\narchive=${@: -1}\nname=${archive##*/}\n'
                                'printf "%s\\n" "$name" >> "$IG_FIXTURE_LOG"\n'
                                'if [[ "$name" == "${IG_CURRENT##*/}" ]]; then\n'
                                '    if [[ "$IG_FAIL_INSTALL" == 1 ]]; then exit 1; fi\n'
                                '    if [[ "$IG_TAMPER_CACHE" == 1 ]]; then printf tampered > "$IG_CURRENT"; fi\n'
                                '    if [[ "$IG_FORCE_LEGACY" != 1 ]]; then rm -f -- "$IG_LEGACY"; fi\n'
                                '    cat -- "$archive" > "$IG_ACTIVE_BYTES"\n'
                                'else\n'
                                '    touch -- "$IG_LEGACY"\n'
                                'fi\n'
                                'printf "%s" "$name" > "$IG_ACTIVE"\n')
        self.upgrade.chmod(0o700)

    def sign_archive(self, archive, private):
        payload = self.root / "checksum-to-sign"
        payload.write_text(hashlib.sha256(archive.read_bytes()).hexdigest() + "  " + archive.name + "\n")
        sig = archive.with_suffix(".txz.sha256.sig")
        sign(private, payload, sig)
        return base64.b64encode(sig.read_bytes()).decode("ascii")

    def keys(self):
        private = self.root / "release-test-private.pem"
        public = self.cache / "release-trust.pem"
        generate_key(private, public)
        return private

    def run_activation(self, fail_stop=False, fail_install=False, fail_start=False, signature=None,
                       tamper_cache=False, force_legacy=False, fail_probe=False):
        script = (activation.replace("@@VERSION@@", version)
                  .replace("@@SHA256@@", hashlib.sha256(self.current_fixture).hexdigest())
                  .replace("@@TRUST_MODE@@", "unsigned" if signature is None else "signed")
                  .replace("@@ARCHIVE_SIG@@", signature or "")
                  .replace("/tmp/impactguard-package.XXXXXXXX", shlex.quote(str(self.root / "private-package.XXXXXXXX")))
                  .replace("/boot/config/plugins/impactguard", shlex.quote(str(self.cache)))
                  .replace("/run/impactguard", shlex.quote(str(self.runtime)))
                  .replace("/var/lib/pkgtools/packages", shlex.quote(str(self.records)))
                  .replace("/usr/local/emhttp/plugins/impactguard/scripts/impactguard-watch", shlex.quote(str(self.watch)))
                  .replace("/usr/local/emhttp/plugins/impactguard/scripts/impactguard-capture", shlex.quote(str(self.legacy)))
                  .replace("/usr/local/emhttp/plugins/impactguard/ImpactGuard.page", shlex.quote(str(self.page)))
                  .replace("/usr/local/libexec/impactguard/impactguard", shlex.quote(str(self.binary)))
                  .replace("/sbin/upgradepkg", shlex.quote(str(self.upgrade)))
                  .replace("/sbin/removepkg", 'printf "remove %s\\n" >> "$IG_FIXTURE_LOG"')
                  .replace("while [[ -n $directory ]]", 'while [[ $directory == "$IG_FIXTURE_ROOT"* ]]')
                  .replace("0:0:755:1", f"{os.geteuid()}:{os.getegid()}:755:1")
                  .replace("0:0:700", f"{os.geteuid()}:{os.getegid()}:700")
                  .replace("0:600:0", f"{os.geteuid()}:600:0")
                  .replace("flock -x -w 5 9", "flock -x -w 0.1 9"))
        return subprocess.run(["bash"], input=script, text=True, capture_output=True, env={
            **os.environ, "IG_FIXTURE_LOG": str(self.log), "IG_CURRENT": str(self.current),
            "IG_FIXTURE_ROOT": str(self.root), "IG_FAIL_PROBE": str(int(fail_probe)),
            "IG_FAIL_STOP": str(int(fail_stop)), "IG_FAIL_INSTALL": str(int(fail_install)),
            "IG_FAIL_START": str(int(fail_start)), "IG_ACTIVE": str(self.active),
            "IG_CAPTURE_LOCK": str(self.lock),
            "IG_TAMPER_CACHE": str(int(tamper_cache)), "IG_ACTIVE_BYTES": str(self.root / "active-bytes"),
            "IG_LEGACY": str(self.legacy), "IG_FORCE_LEGACY": str(int(force_legacy)),
        })

    def prepare_fresh_install(self):
        (self.records / package_name(prior_version)).unlink()
        self.legacy.unlink()
        self.previous.unlink()
        self.previous.with_suffix(".txz.sha256").unlink()
        self.active.unlink()
        commands = []
        for target in (self.binary, self.watch, self.page):
            source = target.rename(self.root / target.name)
            commands.append(f'mv -- {shlex.quote(str(source))} {shlex.quote(str(target))}\n')
        commands.append(f'touch {shlex.quote(str(self.records / package_name(version)))}\n')
        self.upgrade.write_text(self.upgrade.read_text() + "".join(commands))

    def test_fresh_install_probes_worker_before_watcher(self):
        self.prepare_fresh_install()
        result = self.run_activation()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.log.read_text().splitlines(), [self.current.name, "probe", "start"])
        self.assertEqual(self.root.stat().st_mode & 0o777, 0o700)

    def test_failed_fresh_probe_removes_candidate_without_starting_watcher(self):
        self.prepare_fresh_install()
        result = self.run_activation(fail_probe=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.log.read_text().splitlines(), [self.current.name, "probe", "remove " + package_name(version)])
        self.assertFalse(self.current.with_suffix(".txz.sha256").exists())

    def test_upgrade_restarts_only_after_installation(self):
        result = self.run_activation()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.log.read_text().splitlines(), ["stop", self.current.name, "probe", "start"])
        self.assertFalse(self.legacy.exists())

    def test_failed_worker_probe_rolls_back_before_watcher_start(self):
        result = self.run_activation(fail_probe=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Restored the previous ImpactGuard package", result.stdout)
        self.assertEqual(self.log.read_text().splitlines(), ["stop", self.current.name, "probe", self.previous.name, "start"])
        self.assertEqual(self.active.read_text(), self.previous.name)
        self.assertFalse(self.current.with_suffix(".txz.sha256").exists())

    def assert_unsafe_path_rolled_back(self):
        result = self.run_activation()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("worker path or permissions are unsafe", result.stderr)
        self.assertEqual(self.log.read_text().splitlines(), ["stop", self.current.name, self.previous.name, "start"])

    def test_writable_worker_directory_prevents_probe(self):
        self.binary.parent.chmod(0o777)
        self.assert_unsafe_path_rolled_back()

    def test_redirected_worker_directory_prevents_probe(self):
        target = self.binary.parent.rename(self.root / "alternate")
        self.binary.parent.symlink_to(target)
        self.assert_unsafe_path_rolled_back()

    def test_unexpected_executable_mode_prevents_probe(self):
        self.binary.chmod(0o700)
        self.assert_unsafe_path_rolled_back()

    def test_failed_upgrade_restores_previous_watcher(self):
        result = self.run_activation(fail_install=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Restored the previous ImpactGuard package", result.stdout)
        self.assertEqual(self.log.read_text().splitlines(), ["stop", self.current.name, self.previous.name, "start"])

    def use_same_version_fixture(self):
        (self.records / package_name(prior_version)).unlink()
        (self.records / package_name(version)).touch()
        self.legacy.unlink()
        self.active.write_text(self.current.name)

    def test_first_reinstall_recovers_running_watcher_when_stop_script_is_missing(self):
        self.use_same_version_fixture()
        watcher_script = self.root / "verified-watch-script"
        watcher_script.write_bytes(self.watch.read_bytes())
        self.watch.unlink()
        worker = self.root / "verified-worker"
        worker.write_bytes(self.binary.read_bytes())
        self.binary.write_text('#!/bin/bash\nprintf "unverified local executable\\n" >> "$IG_FIXTURE_LOG"\nexit 2\n')
        self.upgrade.write_text(self.upgrade.read_text() +
                                f'install -m 0755 -- {shlex.quote(str(worker))} {shlex.quote(str(self.binary))}\n'
                                f'install -m 0700 -- {shlex.quote(str(watcher_script))} {shlex.quote(str(self.watch))}\n')

        watcher_lock = self.runtime / "host-watch.lock"
        watcher_lock.touch(mode=0o600)
        stop_request = self.root / "stop-request"
        os.mkfifo(stop_request, 0o600)
        watcher = subprocess.Popen(["bash", "-c", 'exec 5<"$1"; flock -x -n 5 || exit 1; '
                                     'printf "ready\\n"; read -r request < "$2"; [[ "$request" == stop ]]',
                                     "fixture-watcher", watcher_lock, stop_request], stdout=subprocess.PIPE, text=True)

        def stop_fixture_watcher():
            if watcher.poll() is None:
                watcher.kill()
            watcher.communicate(timeout=2)

        self.addCleanup(stop_fixture_watcher)
        ready, _, _ = select.select([watcher.stdout], [], [], 2)
        self.assertTrue(ready, "synthetic watcher did not obtain its lock")
        self.assertEqual(watcher.stdout.readline().strip(), "ready")

        helper = self.root / "verified-stop-binary"
        helper.write_text('#!/bin/bash\nset -eu\n[[ "$#" == 1 && "$1" == host-watch-stop ]]\n'
                          '[[ ! -e /proc/self/fd/7 && ! -e /proc/self/fd/8 && ! -e /proc/self/fd/9 ]]\n'
                          'if flock -n "$IG_CAPTURE_LOCK" true; then exit 2; fi\n'
                          'printf "verified stop\\n" >> "$IG_FIXTURE_LOG"\n'
                          f'printf "stop\\n" > {shlex.quote(str(stop_request))}\n'
                          f'flock -x -w 2 {shlex.quote(str(watcher_lock))} true\n')
        with tarfile.open(self.current, "w:xz") as archive:
            archive.add(helper, arcname="usr/local/libexec/impactguard/impactguard")
        self.current_fixture = self.current.read_bytes()

        result = self.run_activation()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(watcher.wait(timeout=2), 0)
        self.assertEqual(self.log.read_text().splitlines(), ["verified stop", self.current.name, "probe", "start"])
        self.assertTrue(self.watch.is_file())

    def test_missing_stop_script_and_unusable_archive_helper_preserve_installation(self):
        self.use_same_version_fixture()
        self.watch.unlink()
        watcher_lock = self.runtime / "host-watch.lock"
        watcher_lock.touch(mode=0o600)
        with watcher_lock.open("r") as held:
            fcntl.flock(held.fileno(), fcntl.LOCK_EX)
            result = self.run_activation()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("could not stop the previous inventory watcher", result.stderr)
        self.assertFalse(self.log.exists())
        self.assertTrue((self.records / package_name(version)).is_file())

    def test_missing_stop_script_and_unsafe_watcher_lock_preserve_installation(self):
        self.use_same_version_fixture()
        self.watch.unlink()
        (self.runtime / "host-watch.lock").symlink_to(self.lock)
        result = self.run_activation()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("inventory watcher lock is unsafe", result.stderr)
        self.assertFalse(self.log.exists())

    def test_failed_same_version_reinstall_restarts_intact_watcher(self):
        self.use_same_version_fixture()
        result = self.run_activation(fail_install=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.log.read_text().splitlines(), ["stop", self.current.name, self.current.name, "start"])
        self.assertIn("intact installed package", result.stdout)

    def test_partial_reinstall_restores_same_version_from_verified_stage(self):
        self.use_same_version_fixture()
        self.upgrade.write_text('#!/bin/bash\narchive=${@: -1}\nprintf "%s\\n" "${archive##*/}" >> "$IG_FIXTURE_LOG"\n'
                                f'if [[ -f {shlex.quote(str(self.page))} ]]; then\n'
                                f'    rm -f -- {shlex.quote(str(self.page))}\n    exit 1\nfi\n'
                                f'touch {shlex.quote(str(self.page))}\n'
                                'cat -- "$archive" > "$IG_ACTIVE_BYTES"\n')
        result = self.run_activation()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Restored the previous ImpactGuard package", result.stdout)
        self.assertEqual((self.root / "active-bytes").read_bytes(), self.current_fixture)
        self.assertTrue(self.page.is_file())
        self.assertEqual(self.log.read_text().splitlines(), ["stop", self.current.name, self.current.name, "start"])

    def test_failed_same_version_reinstall_rejects_conflicting_record(self):
        self.use_same_version_fixture()
        foreign = self.records / package_name(prior_version)
        self.upgrade.write_text('#!/bin/bash\narchive=${@: -1}\nprintf "%s\\n" "${archive##*/}" >> "$IG_FIXTURE_LOG"\n'
                                f'touch {shlex.quote(str(foreign))}\nexit 1\n')
        result = self.run_activation()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("rollback failed", result.stderr)
        self.assertEqual(self.log.read_text().splitlines(), ["stop", self.current.name, self.current.name])

    def test_failed_readiness_rolls_back_before_committing_new_checksum(self):
        result = self.run_activation(fail_start=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Restored the previous ImpactGuard package", result.stdout)
        self.assertEqual(self.log.read_text().splitlines(),
                         ["stop", self.current.name, "probe", "start", "stop", self.previous.name, "start"])
        self.assertEqual(self.active.read_text(), self.previous.name)
        self.assertFalse(self.current.with_suffix(".txz.sha256").exists())

    def test_active_capture_prevents_replacement_and_preserves_current_watcher(self):
        with self.lock.open("r") as lock:
            fcntl.flock(lock.fileno(), fcntl.LOCK_EX)
            result = self.run_activation()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("active ImpactGuard collection", result.stderr)
        self.assertEqual(self.active.read_text(), self.previous.name)
        self.assertFalse(self.log.exists())
        self.assertEqual(self.run_activation().returncode, 0)

    def test_failed_stop_prevents_installation(self):
        result = self.run_activation(fail_stop=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("could not stop the previous inventory watcher", result.stderr)
        self.assertEqual(self.log.read_text().splitlines(), ["stop"])

    def test_upgrade_to_signed_and_rollback_to_authorized_legacy_archive(self):
        private = self.keys()
        candidate = self.sign_archive(self.current, private)
        self.sign_archive(self.previous, private)
        result = self.run_activation(fail_start=True, signature=candidate)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Restored the previous ImpactGuard package", result.stdout)
        self.assertEqual(self.active.read_text(), self.previous.name)
        self.assertTrue(self.legacy.exists())

    def test_signed_upgrade_does_not_touch_unverified_legacy_installation(self):
        private = self.keys()
        result = self.run_activation(signature=self.sign_archive(self.current, private))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("previous cached package for rollback", result.stderr)
        self.assertFalse(self.log.exists())

    def test_older_signed_package_does_not_replace_installed_version(self):
        (self.records / package_name(prior_version)).unlink()
        (self.records / package_name("2026.12.08.18")).touch()
        candidate = self.sign_archive(self.current, self.keys())
        result = self.run_activation(signature=candidate)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("older than the installed version", result.stderr)
        self.assertFalse(self.log.exists())

    def test_signed_upgrade_rejects_rewritten_rollback_archive_and_checksum(self):
        private = self.keys()
        self.sign_archive(self.previous, private)
        self.previous.write_text("rewritten archive")
        self.previous.with_suffix(".txz.sha256").write_text(hashlib.sha256(self.previous.read_bytes()).hexdigest() + "\n")
        result = self.run_activation(signature=self.sign_archive(self.current, private))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("previous cached package for rollback", result.stderr)
        self.assertFalse(self.log.exists())

    def test_unsigned_update_fails_when_a_key_is_enrolled(self):
        self.keys()
        result = self.run_activation()
        self.assertIn("requires a signed package", result.stderr)
        self.assertFalse(self.log.exists())

    def test_signed_upgrade_preserves_signatures(self):
        private = self.keys()
        candidate = self.sign_archive(self.current, private)
        self.current.with_suffix(".txz.sha256.sig").unlink()
        self.sign_archive(self.previous, private)
        result = self.run_activation(signature=candidate)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.root / "active-bytes").read_bytes(), self.current_fixture)
        self.assertEqual(self.current.with_suffix(".txz.sha256.sig").read_bytes(), base64.b64decode(candidate))
        self.assertTrue(self.previous.with_suffix(".txz.sha256.sig").exists())

    def test_signed_upgrade_installs_only_staged_bytes_and_rolls_back_if_cache_changed(self):
        private = self.keys()
        candidate = self.sign_archive(self.current, private)
        self.sign_archive(self.previous, private)
        result = self.run_activation(signature=candidate, tamper_cache=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Restored the previous ImpactGuard package", result.stdout)
        self.assertEqual((self.root / "active-bytes").read_bytes(), self.current_fixture)
        self.assertEqual(self.active.read_text(), self.previous.name)

    def test_missing_or_wrong_signing_key_rejects_candidate_before_activation(self):
        other = self.root / "other-private.pem"
        generate_key(other, self.root / "other-public.pem")
        candidate = self.sign_archive(self.current, other)
        for enroll in (False, True):
            if enroll:
                self.keys()
            result = self.run_activation(signature=candidate)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("signature could not be verified", result.stderr)
            self.assertFalse(self.log.exists())

    def test_rotation_only_allows_old_key_for_rollback(self):
        old = self.root / "old-private.pem"
        generate_key(old, self.cache / "release-rollback.pem")
        private = self.keys()
        self.sign_archive(self.previous, old)
        rejected = self.run_activation(signature=self.sign_archive(self.current, old))
        self.assertNotEqual(rejected.returncode, 0)
        self.assertIn("signature could not be verified", rejected.stderr)
        self.assertFalse(self.log.exists())
        accepted = self.run_activation(signature=self.sign_archive(self.current, private))
        self.assertEqual(accepted.returncode, 0, accepted.stderr)

    def test_failed_legacy_worker_removal_rolls_back(self):
        result = self.run_activation(force_legacy=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Restored the previous ImpactGuard package", result.stdout)
        self.assertEqual(self.active.read_text(), self.previous.name)


class VerifiedInstallTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory(prefix="impactguard-verified-install-")
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        self.cache = self.root / "cache"
        self.cache.mkdir()
        self.private = self.root / "test-private.pem"
        self.public = self.cache / "release-trust.pem"
        generate_key(self.private, self.public)
        self.manifest = self.root / "impactguard.plg"
        self.signature = self.root / "impactguard.plg.sig"
        self.manifest.write_text("<PLUGIN name='impactguard'/>")
        sign(self.private, self.manifest, self.signature)
        self.curl = self.root / "curl"
        self.curl.write_text(
            '#!/bin/bash\nsource=\nfor arg do\n    if [[ "$arg" == https://* ]]; then source=${arg##*/}; fi\ndone\n'
            'cp -- "$IG_TEST_ROOT/$source" "${@: -1}"\n')
        self.curl.chmod(0o700)
        self.plugin = self.root / "plugin"
        self.called = self.root / "plugin-called"
        self.plugin.write_text('#!/bin/bash\n[[ $1 == install && -f $2 ]] && cat -- "$2" > "$IG_TEST_ROOT/plugin-called"\n')
        self.plugin.chmod(0o700)

    def run_verified(self):
        script = (helper.read_text()
                  .replace("/boot/config/plugins/impactguard", shlex.quote(str(self.cache)))
                  .replace("/tmp/impactguard-verified.XXXXXXXX", shlex.quote(str(self.root / "verified.XXXXXXXX")))
                  .replace("/usr/bin/curl", shlex.quote(str(self.curl)))
                  .replace("/usr/local/sbin/plugin install", shlex.quote(str(self.plugin)) + " install")
                  .replace("EUID != 0", f"EUID != {os.geteuid()}")
                  .replace("$uid != 0", f"$uid != {os.geteuid()}"))
        return subprocess.run(["bash"], input=script, text=True, capture_output=True,
                              env={**os.environ, "IG_TEST_ROOT": str(self.root)})

    def test_only_invokes_stock_plugin_tool_with_verified_local_file(self):
        result = self.run_verified()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.called.read_bytes(), self.manifest.read_bytes())
        self.assertFalse(list(self.root.glob("verified.*")))

    def test_changed_manifest_never_reaches_stock_plugin_tool(self):
        self.manifest.write_text("<PLUGIN name='changed fixture'/>")
        result = self.run_verified()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("manifest signature verification failed", result.stderr)
        self.assertFalse(self.called.exists())

    def test_wrong_or_writable_key_never_reaches_stock_plugin_tool(self):
        generate_key(self.root / "different-private.pem", self.public)
        result = self.run_verified()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("manifest signature verification failed", result.stderr)
        self.public.chmod(0o666)
        result = self.run_verified()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("administrator-writable only", result.stderr)
        self.assertFalse(self.called.exists())


if __name__ == "__main__":
    unittest.main()
