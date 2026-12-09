# Data and dependency semantics

## Resource taxonomy

| Kind | Examples | Stable identity guideline |
|---|---|---|
| `container` | Radarr, Plex, MariaDB | Docker container ID + host namespace; separately track template identity |
| `network` | bridge, br0, vpn-net | Docker network ID plus host namespace; stable across capture if same network |
| `pool` | cache_apps, cache_data | Unraid pool ID / FS UUID (verify) |
| `disk` | disk1, nvme device | Device identity with serial redacted for UI, stable pseudonymous key |
| `share` | appdata, domains, media | Share config identity; do not equate with a physical pool |
| `storage_path` | `/mnt/cache_apps/appdata/radarr` | Canonical recorded mount source; flag symlinks/missing paths |
| `vm` | Home Assistant | Libvirt UUID |
| `service` | reverse proxy route, DNS service, streaming | Explicit user-defined service ID or verified config identity |
| `backup` | appdata archive, VM snapshot | Backup catalog ID; readiness separate from existence |
| `host` | Unraid server | Local stable instance namespace; no public telemetry ID |

Current MVP fixture covers `pool`, `container`, `network`, `vm`, `service`, and `backup`; collector emits `container`, `storage_path`, and `network`. Other kinds are planned. Do not mistake this taxonomy for implemented collectors.

## Relation taxonomy (directed dependent → prerequisite)

- `mounts`: container → storage_path or pool **after authoritative resolution**.
- `disk_on`: vm → storage_path or pool.
- `attached_to`: container/vm → network. No automatic peer-to-peer edges.
- `requires`: caller/service → backend component, only explicit endpoint/dependency source or clearly inferred hypothesis.
- `routes_to`: proxy service → target container or network endpoint.
- `reads_from`: app → storage/share path.
- `hosted_on`: volume/resource → physical storage pool when verified.
- `protected_by`: service → backup record only if this is a **catalog association**, not evidence that restore is possible; do **not** count as a runtime outage dependency without relation semantics.

## Provenance and confidence

Every edge requires `confidence: observed|inferred` and at least one `evidence{source, detail, observed_at}` record. `observed` = configuration observation; `inferred` = assumption and not verified. Future schema: add `evidence_id`, `collector_id`, `supporting_value_hash`, `snapshot_id`, `last_seen_at`, `rule_id`, `sensitivity`, `state=active|stale|superseded`. Avoid storing raw secrets in `detail`.

The v1.0 decoder requires a capture time, origin, and explicit node and edge arrays. Times use RFC 3339 and normalize to UTC. A missing evidence time means its source supplied no per-observation timestamp. Duplicate edges with the same endpoints, relation, and confidence merge and retain each distinct observation. Conflicting confidence levels retain their separate evidence. Component IDs are opaque and case-sensitive. They must contain a non-whitespace character, use valid UTF-8 without control characters, and fit in 256 UTF-8 bytes. The repository's graph schema checker enforces the `x-maxUtf8Bytes` keyword for IDs and edge endpoints. Earlier hand-authored fixtures with invalid IDs must update those IDs and their edge references before import. Source adapters should use stable source identifiers or a namespaced hash of a structured identity tuple. Standalone imports require both the source document and normalized JSON to fit in 10 MiB. Unpaired Unicode surrogates, unknown or duplicate JSON fields, broken references, and unsupported versions are rejected before analysis.

## Coverage and freshness

Every collector emits `complete`, `partial`, `unavailable`, or `demo`; include reason and timestamp. Aggregate freshness is the oldest required source. A zero-impact result when Docker is unavailable is **unknown**, not “safe”. When an adapter is offline, preserve last-known observations and mark stale, not suddenly remove its components. Phase 3 persistence must separate last-seen from current.

## Risk score

The current starter score is a deliberately transparent heuristic:

```
score = min(100, 12 * observed_paths + 4 * inferred_paths
                 + 15 * each high-criticality observed consumer
                 + 10 if selected component is high criticality)
```

Bands: low <25, moderate 25–54, high 55–79, critical ≥80. Not probability. This is **prototype behavior**, slated for revision during Phase 2 with scenario severity and blast radius mechanics. Never present `80/100` as “80% chance of failure.”

## Path and graph semantics examples

```text
Radarr --mounts(observed)--> /mnt/cache_apps/appdata/radarr
Radarr --attached_to(observed)--> bridge
Sonarr --attached_to(observed)--> bridge
```

Network outage impacts both Radarr and Sonarr, but Radarr removal **does not imply** Sonarr failure. A `Sonarr -> Radarr` service edge would require separate source evidence.

`Vaultwarden -> MariaDB` may be inferred unless a verified app configuration actually shows that endpoint; production should not parse sensitive env values merely to prove it. An admin can manually attest an integration or connect approved structured config sources.

## Deterministic diff requirements

Canonicalize resource identities and normalized properties; exclude ephemeral container uptime, IP lease chatter, temperature, timestamps, transient health and result ordering from configuration hash. Store stable semantic changes: mounts, image ref/digest, ports, network attachments, start ordering rules, VM disk XML, share pool allocation. Add separate operational event timeline. This avoids flooding history with uninteresting polling changes.
