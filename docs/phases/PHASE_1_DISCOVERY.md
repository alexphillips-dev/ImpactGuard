# Phase 1 — Dependency discovery and inventory graph

**Outcome:** a truthful, explainable graph representing what has been discovered, with explicit incompleteness. **Not** a claim that every app dependency can be found automatically. Deliverable: read-only collectors + graph + basic interactive explorer + coverage dashboard.

## Iterative implementation

### Step 1 — Contracts

Define node and edge schemas, stable IDs, versioning, provenance and stale-data flags. Distinguish (a) runtime observed state, (b) persisted desired Unraid Docker template state, (c) manually attested or inferred dependencies. Enforce `From dependent -> To prerequisite`. Normalize sorting, ensure no dangling references, and merge duplicate evidence without doubling blast-radius counts.

### Step 2 — Docker

- Request container inventory including stopped and paused containers (full metadata, not logs).
- Extract sanitized image name/digest, container ID, status, port binding and restart settings. **Do not collect `Config.Env` or secrets in labels**.
- Collect `Mounts` source, destination, type, read-only state and bind device metadata where appropriate; map source path as its own node first. Mark inaccessible path only when a safe metadata existence check was allowed.
- Collect all `NetworkSettings.Networks` entries; distinguish `host`, `none`, `bridge`, `br0`, custom networks and multiple attachments; template networks may differ from runtime.
- Reconcile Unraid XML templates and active Docker inspect into separate `desired` and `actual` configurations; preserve pending changes as evidence.
- Respect Unraid 7.4 multi-network handling: multiple custom networks are now supported in the 7.4 release-candidate line; do not assume the old single-network model.

### Step 3 — Storage ownership and share policy

- Enumerate array devices, pools, filesystem types, mount points, allocation rules, and share primary/secondary storage settings through **verified version-specific sources**.
- Resolve direct `/mnt/cache_apps/appdata` mounts only after establishing `cache_apps` as an actual mounted pool. A directory name alone is insufficient.
- `/mnt/user/share` is a virtual/union share: do not assign one backing device based on string matching. Link to share node and any **known** candidate storage with evidence and explicit ambiguity.
- Handle stopped array, unmounted pool, broken symlink, duplicate labels, device replacement preserving pool name, Btrfs multi-device and ZFS dataset/subdataset mountpoints.
- Record path versus pool, and whether paths may be relocated by mover/shares; preserve warnings when resolution is not possible.

### Step 4 — VMs

- Discover definitions from libvirt in read-only mode: UUID, name, state, disk source paths, disk device types, network interfaces/bridges and autostart when available.
- Do not attach to VM consoles, access guest OS, read guest secrets, or change domain state.
- Add vm → storage_path and vm → network edges. Only promote path → pool after verified ownership resolution.

### Step 5 — Explicit application relations

- Start with user-declared service dependencies in a safe local config file (approved typed schema). Add optional parsers for known proxy routes/download client integrations, strictly with opt-in and secret stripping.
- Infer potential service dependencies only when heuristics have visible rationale and no credential scanning. Shared networks/ports *never* imply peer service dependency.

### Step 6 — UI and coverage

- Global inventory filterable by kind, status, collector, freshness, source and confidence.
- Graph: node selection, dependency direction arrows, observed solid vs inferred dashed, evidence modal, accessible list alternative, unreadable-large-graph fallback to local neighborhood.
- Coverage tiles include `Complete`, `Partial`, `Unavailable`, `Demo`; a graph with few nodes and unavailable Docker must not suggest no dependencies.
- Refresh: manual request + scheduled background polling with source-specific throttling, maximum timeouts and cancellation. Full refresh on plugin start and after major events; no rapid polling of unavailable hosts.

## Failure modes / tests

| Fixture | Expected behavior |
|---|---|
| Running Plex + stopped Radarr | Both included; actual states distinguished |
| Two apps on bridge | Both attach to bridge; neither depends on the other |
| Container with `/mnt/user/appdata` | Share reference and unresolved pool mapping |
| VM disk `/mnt/cache_apps/domains/test.img` | VM → disk path; pool association only after ownership validation |
| Docker daemon down | Source unavailable, last-known data stale, no empty-success scan |
| Renamed container same ID | Identity stable; display name changes only |
| Absent ZFS pool | Flag unmounted; don't infer storage is healthy |
| Malformed XML | Partial collector error; don't delete prior good graph |
| Docker 7.4 multi-network | Capture all attachments; no assumption first is primary |

## Phase completion gate

- Collector source matrix on at least two supported 7.x releases plus a sample multi-network 7.4 system.
- All graph edges have provenance, timestamp/freshness and no invalid references.
- No secrets in capture or UI; no commands mutate Docker/storage/VM state.
- Synthetic fixtures and anonymized lab capture pass regression suite.
- User can discover an actual container's mounts and read its evidence trail.
- Documented unknowns and coverage are visible; otherwise phase is not done.

**Existing starter progress:** graph and UI local prototype plus partial Docker CLI inspector; remaining items are tasks IG-001 through IG-008.
