#!/usr/bin/env bash
# Run after test-unraid-package.sh, with permission to create a mount namespace.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
package=${1:-$PWD}
archive=$(python3 - "$package" <<'PY'
from pathlib import Path
import hashlib
import sys
import xml.etree.ElementTree as xml

root = Path(sys.argv[1])
manifest = xml.parse(root / "impactguard.plg")
archive = root / "archive" / Path(manifest.findall("FILE")[1].attrib["Name"]).name
with archive.open("rb") as stream:
    if hashlib.file_digest(stream, "sha256").hexdigest() != manifest.findtext("FILE/SHA256"):
        raise SystemExit("Worker test package checksum mismatch")
print(archive.resolve())
PY
)

# The worker has fixed paths. Shadow both trees privately and let the kernel
# discard the fixtures when this namespace exits.
unshare --mount --propagation private -- bash -seu -- "$archive" <<'SHELL'
mount -t tmpfs -o mode=0755,nosuid,nodev tmpfs /usr/local
mount -t tmpfs -o mode=0755,nosuid,nodev tmpfs /run
umask 077
mkdir /run/impactguard
install -m 0600 fixtures/homelab.json /run/impactguard/snapshot.json
tar -xf "$1" -C / usr/local/libexec/impactguard usr/local/emhttp/plugins/impactguard/{bridge.php,i18n.php}
cd /
exec 3>/run/impactguard/.web-read-1.lock
flock -n 3
python3 - <<'PY'
import json
from pathlib import Path
import subprocess

parent = Path("/usr/local/libexec")
binary = parent / "impactguard/impactguard"
snapshot = Path("/run/impactguard/snapshot.json")

def invoke(*args, success=True):
    result = subprocess.run([binary, *args], pass_fds=(3,), capture_output=True, timeout=10,
                            env={"PATH": "/usr/bin:/bin", "LANG": "C", "TZ": "UTC", "GOMEMLIMIT": "192MiB"})
    assert result.returncode == (0 if success else 1), (args, result.returncode, result.stderr)
    return result

def read(route, query="", status=b"200"):
    result = invoke("web-api", route, query)
    code, identity, body = result.stdout.split(b"\n", 2)
    assert code == status and not result.stderr
    if route == "diagnostics":
        assert not identity
    return json.loads(body)

for mode in (0o755, 0o700):
    parent.chmod(mode)
    invoke("web-worker-check")
    assert read("graph")["origin"] == "synthetic-demo"
    assert read("status")["snapshot_id"]
    assert read("diagnostics")["snapshot"]["state"] == "available"
    assert read("diagnostics", "workspace=1")["support"]["snapshot"]["state"] == "available"
    assert parent.stat().st_mode & 0o777 == mode
    assert snapshot.parent.stat().st_mode & 0o777 == 0o700
    assert snapshot.stat().st_mode & 0o777 == 0o600

# Exercise the packaged PHP bridge with its real lock and framing checks.
def bridge(status):
    script = """
    require '/usr/local/emhttp/plugins/impactguard/bridge.php';
    $result = ig_run(['web-api', 'diagnostics', 'workspace=1'], 10);
    if ($result === null || $result[1] !== '') exit(1);
    echo json_encode([$result[0], json_decode($result[2], true)]);
    """
    code, body = json.loads(subprocess.check_output(["php", "-r", script], timeout=12))
    assert code == status
    return body

assert bridge(200)["support"]["snapshot"]["state"] == "available"
# The parent can still execute this binary. The child must never retry as root.
binary.chmod(0o700)
for args in [("web-worker-check",), ("web-api", "graph", "")]:
    failure = invoke(*args, success=False)
    assert b"worker_permission_denied" in failure.stderr and not failure.stdout
for query in ("", "workspace=1"):
    assert read("diagnostics", query, b"503") == {
        "error": "ImpactGuard is temporarily unavailable.", "code": "worker_permission_denied"}
assert bridge(503)["code"] == "worker_permission_denied"
binary.chmod(0o755)
assert bridge(200)["support"]["snapshot"]["state"] == "available"
snapshot.write_bytes(b"{")
invoke("web-worker-check")
assert read("diagnostics")["snapshot"]["state"] == "invalid"
assert b"worker_exit_failed" in invoke("web-api", "graph", "", success=False).stderr
print("Packaged worker privilege drop, restricted directory, fallback and recovery passed")
PY
SHELL
