# Architecture and implementation blueprint

## Design choice

A host-aware plugin is appropriate because the product needs storage and VM metadata that may not be available to a non-privileged Docker container. But the **decision engine does not need to run as root** or know Unraid's WebGUI internals. Design as layered adapters feeding a portable analysis core.

```text
Unraid 7 authenticated WebGUI ─┐                Unraid 8 plugin SDK (future) ─┐
                               └── presentation adapter ────────────────────┤
                                                                             v
                                    authenticated local API / IPC gateway
                                                    |
      ┌───────────────┬──────────────────────────────┴─────────────────┐
      v               v                                                v
  impact engine   snapshot/diff engine                         readiness/plan engine
      |               |                                                |
      └─────────────────────────── normalized graph model ──────────────┘
                                      ^
                                      |
                             collector normalization
                                      ^
           ┌──────────────┬───────────┴─────────────┬───────────────┐
           |              |                         |               |
       Docker CLI     Unraid API                 storage map      libvirt XML
       + templates    GraphQL (optional)        + mount table    (read-only)
```

The shipped Unraid 7 adapter authenticates through the WebGUI and passes a bounded snapshot to an unprivileged Go analysis worker. A separate root-side collector reads Docker, libvirt, and storage metadata with optional Unraid GraphQL enrichment. The Go core powers the Dependency Map, Maintenance Planner, boot-local comparison, and the operator-catalog recovery CLI. Standalone mode analyzes an explicitly supplied capture or demo fixture on loopback.

## Runtime components

### 1. Collector supervisor

The watcher coalesces host signals into scoped jobs. Watcher and interactive captures run in supervised worker processes with a 30-second deadline, per-source status, and a private capture lock. The installer requires an initial watcher heartbeat before committing activation. Docker and libvirt discovery use fixed root-side adapters, while analysis receives only validated snapshots.

### 2. Normalizer

Converts collectors' raw results to stable resource IDs and canonical edges. Preserve raw provenance in a sensitive ephemeral buffer only if required for diagnostics; persist **only redacted metadata**. Stable IDs: Docker full IDs internally (but avoid showing them in exports), pool FS UUID when available plus stable host-local namespace, libvirt domain UUID, network ID. Names are display labels and can change. Provide migration for identity reassignments.

### 3. Graph store

The versioned graph contains typed nodes, evidence-backed edges, a capture timestamp, source coverage, and warnings. `From` requires `To`. The current snapshot is published atomically. Boot-local history retains bounded, immutable JSON snapshots under `/run/impactguard` and verifies their digests on load. Persistent SQLite storage remains a future design decision.

### 4. Impact engine

Start from selected node and traverse reverse dependency edges, keeping at least one strongest explainable path per impacted resource. Observed paths outrank inferred paths, direct paths outrank longer equivalent paths, cycles terminate, uncertain hops stay uncertain. Keep impact **mechanism** separate from **outage prediction**. Example: migrating a bind mount may have no downtime if properly orchestrated; a failure scenario implies unavailability; an update may restart a container and cause transient interruptions.

### 5. Preflight rules engine

Typed rule registry, not arbitrary scripts. Rules can inspect snapshots, source coverage, path existence (only where safe), image pulls pending (metadata only), port bindings, VM disk paths, moved appdata, backup status, and explicit application links. Each finding has severity, evidence, source, remediation suggestion, check freshness, and suppression policy (never silently suppressed).

### 6. History and correlator

History compares captured identities, relationship evidence, and configuration. Runtime path resolution and physical backing checks do not create configuration changes. A data-member addition or removal requires a positive observation and a complete, comparable census of the same pool in the other capture. Causal incident attribution remains planned.

### 7. Recovery readiness engine

The local recovery CLI evaluates an operator-supplied catalog of artifacts and restore evidence against captured dependencies. Verified readiness requires a timestamped test, a matching artifact and scope, and current evidence for relevant sources. Recovery plans describe manual operations.

### 8. Presentation / UX

Native panel when supported by authenticated WebGUI, via a minimal version adapter. Dashboard, graph, impact, configuration timeline, recovery checklist. No insecure bypass routes. All user-originated strings escaped. Display source coverage prominently and include evidence drill-down.

## Critical data flow

1. Schedule refresh; per-adapter capabilities and deadlines checked.
2. Adapter returns normalized resource facts + coverage (success / partial / unavailable).
3. Normalizer canonicalizes identities, mount paths, relations and confidence; records evidence.
4. Graph validates no duplicate IDs / dangling edges / invalid confidence / empty evidence.
5. Publish the snapshot atomically. When a collector fails, eligible last-good facts retain their original observation time and carry stale source status.
6. User submits scenario via authenticated API; analyzer reads **immutable** snapshot, not live commands.
7. Analyzer returns impacted list, observed vs inferred, source freshness, risk heuristic, evidence paths, warnings.
8. The UI shows observed effects and evidence gaps. The recovery CLI uses the same dependency and scoped freshness contracts.

## Storage correctness

`/mnt/cache_apps/appdata`, `/mnt/cache/appdata`, `/mnt/disk1/foo`, and `/mnt/user/foo` mean different things. `/mnt/user` aggregates shares and may span pool, array or both depending on share configuration/mover. Do not claim a pool dependency solely from a `/mnt/user` bind mount. Resolve with authoritative share settings and actual files only where read-only metadata permits; mark unresolved paths as `ambiguous` and report that result explicitly. On ZFS, distinguish physical pool/device membership from mountpoint; on Btrfs, likewise. Handle symlinks, rootless bind mounts, subvolumes, snapshots and stale/unmounted paths without canonicalizing across symlinks recklessly.

## Service dependency inference

- **Observed:** exact configured endpoint reference (from an approved source), explicit dependency declaration, known reverse proxy target, container mount or network attachment observed in Docker inspect, VM disk mapped from libvirt XML.
- **Inferred:** heuristics like application role or known integration (e.g. Sonarr may use a download client) **only if explanation is visible**.
- **Not an edge:** two containers both on `bridge`, sharing a port number on different IPs, matching names, co-located on a pool without a direct mount, default app assumptions.

## API and security strategy

The standalone listener binds to loopback and exposes read-only HTTP. On Unraid, the PHP bridge verifies the WebGUI session and applies CSRF checks to capture requests. Fixed worker entry points keep root-side collection apart from unprivileged analysis. The support export uses allowlisted data.

## Stable versioning and migration

Graph schema version (`1.0` now), API (`/api/v1`), collector adapters identified by capability set and target Unraid version. Changes in semantics require schema migration and golden fixture updates. Avoid using Unraid internal/private field names as durable internal keys.

## Performance strategy

- Bound inspect output, depth, node/edge counts, and snapshot size (tunable).
- Incremental collector refresh by source; single-flight coalescing under load.
- Index reverse edges once per graph; debounce UI search and large graph layouts.
- For 500 nodes / 2,000 edges, target sub-2-second impact reports on typical hardware; benchmark before promising it.
- Timebox external commands. Use exponential backoff only for unhealthy adapters, not a tight polling loop.

## Future architecture decisions to record

- Use of Unraid GraphQL vs local host CLI on each version; prefer supported API where adequate.
- Whether native plugin needs its own Go binary at all under Unraid 8; may move to system service via new SDK.
- SQLite schema, migration mechanism, file placement on persistent non-USB location.
- What safety hooks and permissions the Unraid 8 SDK exposes, once officially published.
