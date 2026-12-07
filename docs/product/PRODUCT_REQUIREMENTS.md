# Product requirements document (PRD)

- **Product** ImpactGuard
- **Audience** Unraid administrators who manage containers, pools, and VMs.
- **Scope** Offline-first, read-only maintenance impact analysis.
- **Status** Native development preview, with remaining release gates in the backlog.

## Problem and opportunity

Operators can monitor disk health and back up configuration, but often cannot answer: **“What else relies on this pool, network, container, path, or VM, and what should I verify before a change?”** Maintenance failures are often caused by incomplete mental maps: containers share appdata, backup coverage is assumed, an Nginx proxy points to a renamed container, a VPN container changes networks, or a VM disk lives on a pool scheduled for removal.

ImpactGuard must help operators make deliberate changes with clear evidence. Its advantage is the combined workflow of **discovery → impact preview → change evidence → recovery readiness**. Existing products may overlap in parts; this project should not claim unique market monopoly without a new market audit.

## Jobs to be done

1. **Storage migration:** Before replacing a cache NVMe, discover exact consumers of direct mounts or virtual disks and whether appdata backup records can be independently verified.
2. **Docker network change:** Before changing `br0`/bridge/VPN or adding a second network, identify attached containers, interface assumptions, and services explicitly dependent on each endpoint.
3. **Container update:** Before recreating MariaDB or a reverse proxy, identify explicit upstream/downstream dependencies, port mappings, and planned downtime windows.
4. **Unexpected outage:** After a component disappears, compare the last healthy snapshot with current configuration and surface evidence-supported suspects, **not** blame as fact.
5. **Recovery review:** Turn identified dependencies into a prerequisite-ordered checklist with backup evidence, unknowns, post-change validation and rollback.

## Core UX flow

Landing view: system coverage, resource counts, freshness timestamp, high-risk flags, data sources. Select component → choose scenario → inspect affected resources grouped by observed/inferred → drill into evidence paths → inspect preflight checks and recovery prerequisites → export a human-readable plan. No button in v1 performs a host write.

## Capability map

| Capability | MVP phase | Example acceptance criteria |
|---|---|---|
| Docker discovery | 1 | Running and stopped containers, mounts, actual networks captured or coverage flagged |
| Storage discovery | 1 | Pools, devices, shares and direct/ambiguous backing paths separate |
| VM discovery | 1 | Domain name, disks, NIC attachments from read-only libvirt XML |
| Dependency graph | 1 | Edges all have evidence and typed relationship; no fabricated network peers |
| Impact engine | 2 | Reverse reachability, confidence propagation, cycle-safe paths |
| Preflight validation | 2 | Risk and blockers reflect configured scenario and source freshness |
| Snapshot history | 3 | Canonical diff, redacted stored metadata, retention and database recovery |
| Failure correlation | 3 | Time-bounded suspect ranking with uncertainty and source records |
| Recovery readiness | 4 | Provenance for backup existence, restore test, recovery plan and uncertainty |
| Guided checklist | 4 | Dependency ordering, prerequisites, rollback checkpoints, exportable offline |

## Non-functional requirements

- **Safety:** Analysis, collection, viewing and report export cannot trigger destructive host actions. Any later execution mode is a separately reviewed product and requires explicit approval.
- **Privacy:** Local-only storage and service operation. No cloud, no telemetry by default. Never collect environment variable values or secrets.
- **Performance:** Design target (not benchmarked): under 2 seconds impact query at 500 nodes / 2,000 edges and under 10 seconds for typical metadata refresh, excluding stalled vendor commands. Enforce timeouts and bounded memory.
- **Reliability:** Partial collector failures never erase last known good data silently; stale data clearly timestamped; no outage triggered by scan.
- **Compatibility:** Unraid 7.2+ initial target; verify each minor release; Unraid 8 adapter only once the official SDK is published.
- **Accessibility:** Keyboard navigation, visible focus, semantic controls, color-independent confidence labels, reduced-motion fallback, readable contrast.
- **Auditability:** Every assessment includes source snapshot, graph version, analysis version, scenario, evidence links, and unverified claims.
- **Storage footprint:** Bounded snapshots and cache, configurable retention; avoid excessive writes to boot flash.

## User stories and success measures

| Story | Success measure |
|---|---|
| Operator checks pool replacement | All direct bind/VM disk consumers surfaced with confidence and source detail |
| Operator evaluates broken mapping | Error is reproducible in a fixture; exact offending mapping shown |
| Operator sees unknown backup readiness | UI reports **unknown**, not **protected** |
| Operator changes VPN container network | Correct dependent paths, no false container peer dependencies |
| Operator compares pre/post inventory | Deterministic diff and timestamps; sensitive fields redacted |
| Operator exports plan | Clear non-destructive order, verification checklist, rollback notes |

## Explicit out of scope in v1

Autonomous migration, disk formatting, array start/stop, ZFS modifications, updating containers, restoring real data, stopping VMs, secret scraping, external AI, paid subscription dependencies, proving zero downtime, predicting exact failure probability, and unreviewed remote service exposure.

## Product risks

- Dependency detection false negatives because app-level services can be hidden in config/environment or external endpoints.
- False positives from mere co-location or Docker network attachment.
- Ambiguous storage ownership for Unraid `/mnt/user` paths.
- Plugin privileges; raw Docker socket and libvirt controls are powerful.
- Unraid 7.x / 8 transition and shifting plugin lifecycle.
- Overclaiming backup viability from file existence rather than an actual verified test.

**Mitigation:** confidence, provenance, coverage, verified/suspected language, isolation, versioned adapters, incremental source implementations, lab gates, no destructive execution.
