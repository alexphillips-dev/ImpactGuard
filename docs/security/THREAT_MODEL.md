# Security threat model and safety architecture

**Risk designation:** High sensitivity due to potential host-root integration, Docker socket and virtual machine metadata. This starter must **not** be installed as a privileged host service without further security work.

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

## Read-only is a behavioral requirement, not a privilege guarantee

`docker ps`, `docker inspect`, `virsh dumpxml`, `zpool list` and `stat` are read operations; **the process that can talk to Docker's socket may still issue destructive commands if exploited**. Model: minimize privileged process size, restrict IPC to typed known requests, run analysis/UI unprivileged, no shell invocation, consider OS MAC controls in Unraid 8, and document residual root capability. Production must be audited even if its API exposes only GET.

The current prototype's `collect-docker` invokes Docker CLI using `exec.CommandContext` with fixed subcommands. It does not pass user-selected shell commands. It should still be treated as privileged when Docker is available. Real collector design must not be deployed from this archive as-is.

## Prototype network posture

- `serve` rejects all non-loopback addresses, no TLS/public remote listening.
- Local `http://127.0.0.1:8787` is a **development UI only**. Loopback is not sufficient for multi-user host authorization; localhost malware can still access it.
- APIs are GET-only; no dynamic `exec`, arbitrary paths or changes in HTTP handlers.
- Response security headers: CSP, `nosniff`, `DENY` frame, no-referrer and no-store.
- Browser uses DOM-safe text nodes. No external CDN/fonts/analytics/third-party dependencies.
- Do not add `--allow-remote` to the prototype; instead implement an authenticated gateway.

## Secure production target

1. Frontend served from Unraid WebGUI origin, honoring its login and CSRF posture.
2. Authenticated server adapter proxies requests over a Unix domain socket to non-root analysis service with restrictive socket permissions. Use explicit per-request session validation, not simply trusting a header sent by browser.
3. Dedicated collector helper uses fixed protocol and small allowlisted operations, rate limiting, bounded outputs and process timeout, with no generic filesystem read or command-run endpoint.
4. Keep elevated portion as short-lived as practical and avoid continuous root process when supported by OS.
5. Validate ownership/mode of socket and state directories at startup; fail closed on mismatch.
6. Prevent secret access and leakage by default. All log output structured and bounded; redact tokens, credentials, query strings and sensitive paths where appropriate.
7. Install/upgrade/uninstall paths reviewed for privilege escalation, symlink traversal and hostile filenames.
8. If a future write mode is proposed, require an explicit RFC, role enforcement, confirmation matching the precise target, immutable plan checksum, review gates, operation allowlist, transactional rollback where possible, and lab testing. No such mode exists in v1.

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
