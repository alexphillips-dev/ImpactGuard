# Security threat model and safety architecture

The installed Unraid adapter handles host inventory, workload metadata, and credentials for enabled local integrations. The WebGUI gateway and native supervision run with host privileges. The controls below describe the shipped architecture and its remaining trust boundaries.

## Assets to protect

- Data on all Unraid pools, arrays and shares; file permissions and user data.
- Docker containers, the Docker daemon, registries, images, Compose files and host networking.
- VM definitions, disks and libvirt controls.
- Unraid WebGUI login/session, API keys and host identity.
- Stored graph metadata including mount paths, network IPs, service names and backup locations.
- Backup artifacts and restore procedures.

## Attack surfaces and trust boundaries

| Boundary | Threat | Required safeguard |
|---|---|---|
| Web browser → API | Unauthorized reading of topology or command injection | Same-origin authenticated Unraid session for production; static typed routes, no arbitrary command parameter |
| Local analyzer → host collector | Privilege escalation via Docker/libvirt | Separate privileged collector with fixed read operations and protected IPC; no generic exec endpoint |
| Collector → external services | SSRF from arbitrary proxy targets | No arbitrary network requests from collected metadata; allowlisted read-only query adapters |
| Snapshot files → user | Sensitive paths, hostnames, IP disclosure | 0600 permissions, local-only, export redaction, opt-in support bundles |
| Graph metadata → HTML | XSS from container names/labels | Render with `textContent`, escape all source content; CSP, tests |
| Runtime integration → Unraid WebGUI | Authentication bypass, CSRF | Verify WebGUI middleware/proxy for target release, no unauthenticated listener |
| `.plg` release → root host | Supply-chain compromise | Pinned checksums, signed release process, reproducible build, review installer scripts |
| Backups → readiness claims | False sense of recoverability | Proof of successful restore with target scope; default unknown |

## Read-only runtime boundary

- Workload collection uses fixed typed operations. The authenticated gateway admits up to six concurrent read workers and one foreground capture. The native capture lock also serializes the foreground and watcher captures. The unprivileged analysis process receives bounded private inputs via standard input.
- Native collection and Docker and libvirt event streams run in short-lived or supervised brokers with private PID and mount namespaces. The broker filesystem view is recursively read-only, device nodes are disabled by default, and a syscall filter permits only specific read ioctls for the supported storage providers. The broker drops mount and kernel-administration capabilities. An unavailable sandbox yields unavailable collection evidence.
- Socket-enabled brokers require local Unix service sockets. Docker uses fixed list, inspect, information, and event operations, libvirt uses its read-only connection, and the optional Unraid API uses fixed queries and verifies its local peer. The Docker daemon socket grants broad authority to its clients. These operations and their client libraries remain inside the trusted computing base.
- Refresh writes inventory, history, and diagnostics under the private boot-local ImpactGuard state directory. Manual refresh uses the same capture endpoint as automatic refresh. The watcher can publish an optional local UI hint and explicitly configured native notifications. Native alerts can use the administrator's Unraid notification transports.
- Btrfs reads topology and counters from the pinned mounted filesystem descriptor. Planner binds verified storage to the capture, watcher heartbeat, and matching host mount generation. Missing or stale evidence produces an uncertain result.

Native readers need the supported x86-64 Linux namespace and seccomp interfaces. The gateway, state writer, watcher controller, installer, and trusted Unix services are privileged. A local administrator can modify the host and enroll a release key. Live Unraid qualification includes the host kernel and actual device and daemon behavior.

## Prototype network posture

- `serve` rejects all non-loopback addresses, no TLS/public remote listening.
- Local `http://127.0.0.1:8787` is a **development UI only**. Loopback is not sufficient for multi-user host authorization; localhost malware can still access it.
- APIs are GET-only; no dynamic `exec`, arbitrary paths or changes in HTTP handlers.
- Response security headers: CSP, `nosniff`, `DENY` frame, no-referrer and no-store.
- Browser uses DOM-safe text nodes. No external CDN/fonts/analytics/third-party dependencies.
- Do not add `--allow-remote` to the prototype; instead implement an authenticated gateway.

## Native production controls

- The same-origin Unraid WebGUI validates the session and CSRF token. The gateway routes authenticated traffic to fixed worker commands. Analysis uses private process pipes and runs as an unprivileged user.
- The signed installation path verifies the complete manifest against a maintainer key enrolled through an independent channel before executing it. The manifest verifies the archive and any rollback candidate against the enrolled key. See [signed installation and key rotation](../integrations/UNRAID_DEV_PACKAGE.md).

## Privacy and persistence

The graph itself may disclose internal network structure, hostnames, and path names. Enforce least privilege, no telemetry, encrypted-at-rest only if key handling can be secure, local offline operation, retention bounds, import validation, and default sanitized export. Never store Unraid API key in browser storage or send it in graph JSON. Avoid collecting or displaying raw environment variables, Docker registry auth, VM disks' contents, or backup archive contents.

## Abuse tests / required controls

- Unknown/malformed route/query returns JSON error, not stack trace or raw command output.
- A container name containing `<script>` is displayed as literal text.
- No browser network traffic to external origins during demo.
- Graph file with unknown fields or duplicate IDs fails validation.
- CLI cannot bind to 0.0.0.0 or a public address.
- Template containing shell metacharacters remains data only.
- Docker daemon failure is reported; no fallback root login or shell.
- Capture never emits `Config.Env` values; secrets redacted from logs.
- Flooding refresh requests cannot trigger unbounded child process forks.
- Unauthorized WebGUI sessions cannot fetch graph/impact after host integration.
- Installer fails closed when release hash/signature mismatch; uninstall preserves user config only with opt-in.

## Security release blocker policy

Any unauthorized host write, raw credential leakage, unauthenticated network exposure, arbitrary command execution, path traversal, XSS, or corrupted snapshot deletion **blocks the beta release**. A reviewer must sign off on `IG-019` and `IG-020` before native plugin installation instructions may be published.
