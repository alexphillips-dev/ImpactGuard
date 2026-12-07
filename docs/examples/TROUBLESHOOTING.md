# Developer troubleshooting and common pitfalls

- **Go not installed:** Install a supported maintained Go release; the module currently targets minimum language version Go 1.23. Use a maintained toolchain for security-sensitive production releases.
- **Port 8787 busy:** Run `go run ./cmd/impactguard serve -listen 127.0.0.1:8790`, not 0.0.0.0. No port-kill script is provided because that can terminate unrelated services.
- **Docker CLI missing:** The demo works without Docker. The optional `collect-docker` command requires local Docker CLI + accessible daemon; a failure is expected on systems without it.
- **Collector needs root on Unraid:** Do not add root escalation in the HTTP service. Design and audit the privileged collector and IPC in IG-008/019.
- **No paths under cache_apps detected:** A `/mnt/user` bind source is intentionally not mapped to a pool by name. Need actual Unraid storage/share metadata.
- **Risk reports critical for cache_apps:** This is the *synthetic fixture* with many observed mounts and a heuristic score. It is not a live pool health or failure probability.
- **UI shows simulated status:** This is by design; the demo is not connected to an Unraid server.
- **Files in `/boot/config/plugins` not present:** Native Unraid installer is not part of this starter; read integration notes before building it.
- **Graph JSON contains unexpected fields:** Strict Go decoder rejects extra keys to avoid silently discarding unknown semantics; update schema and version with tests when extending.
- **No trusted API documentation:** Capture GraphQL schema from actual running Unraid target version or use official docs and mark any unsupported fields as unverified. Do not guess.
- **File path/hostname privacy:** Real captures are sensitive metadata. Keep `local-data/` local and redact before sharing.
