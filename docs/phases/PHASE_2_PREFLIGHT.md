# Phase 2 — Change-impact simulator and preflight validation

**Outcome:** select a component + a planned operation and receive an explainable, scenario-aware **potential impact** report. Nothing is actually modified. Core engine starts in `internal/analysis/impact.go` and will require scenario-specific expansion.

## Scenarios (separate semantics, not only labels)

| Scenario | Hazard | Key questions | Required safe findings |
|---|---|---|---|
| Pool unavailable | Mounted data becomes inaccessible | Who has direct mounts / VM disks? Is share backing uncertain? | Direct consumers, propagated services, unknown backup |
| Pool removed | Device/pool permanently absent | Is appdata relocated first? Any mover or share dependencies? | Blocking unrelocated direct paths, data loss warnings |
| Container update/recreate | Endpoint restart / config drift | Who calls container? Image ref and template changes? | Explicit callers, health checks, shared data paths |
| Network update | Loss of reachability / new IP or subnet | Which attachments or explicit endpoints affected? | L2 attachments and configured routes; no peer false positives |
| Storage path move | Broken binds or VM vdisk paths | Which current absolute paths become invalid? | Exact path consumers and an operator validation list |
| VM migration | Disk and network references change | What backs vdisks? Which service depends on guest? | Disk paths, target storage conditions, verification checks |

## Detailed analyzer algorithm

1. Validate the component, scenario, graph schema, collector coverage and snapshot age.
2. Normalize scenario-specific failure mechanism (availability, reachability, path change, endpoint restart, persistent data loss).
3. Build reverse index of **semantically relevant** edges. Not every relation propagates in every scenario. Example: an offline backup catalog resource should not be an automatic downstream outage signal.
4. Perform reverse BFS / best-path search with visited key `(node, certainty, mechanism)` to prevent cycles. Prefer observed over inferred explanation, then fewer hops.
5. Classify each impacted resource: `direct`, `transitive`, `hypothesis`, `unknown`. Record one or more source-supported evidence paths and what must be true for impact to occur.
6. Run scenario rules: missing path, stale template/network, denied port mapping, backup state, unresolved storage ownership, disabled collector.
7. Score heuristic severity (not probability) with criticality, impact reach, source freshness and scenario. Keep `unknown` instead of safely green when key source absent.
8. Return report + deterministic serialization and evidence-only recommendations. Never execute remediation.

## Preflight rule structure

```json
{
  "rule_id": "IG-STORAGE-001",
  "kind": "missing_mount_source",
  "severity": "blocker",
  "component_id": "container:example",
  "check_status": "observed",
  "evidence": [{ "source": "docker.inspect", "detail": "Bind source /mnt/cache_apps/appdata/example is missing" }],
  "manual_action": "Confirm storage pool mount and backup before editing container template",
  "auto_fix_available": false
}
```

No free-form shell commands in rule definitions; all rule execution code is reviewed and fixed in source. A user-provided string can only be compared to safe metadata, never passed to a shell.

## Rule priorities

1. **BLOCKER:** selected target absent/stale, live pool storage not mounted, no valid path mapping, missing critical recovery prerequisite when data would be destroyed.
2. **WARNING:** inferred dependency, mismatch between runtime and template, missing backup verification, port overlap risk, outdated snapshot, insufficient evidence for share backing.
3. **INFO:** update may cause temporary restart, read-only source path, service check reminder, changed IP classification.

## False-positive protection

- Network attachment does not imply a service calling another container.
- Failed rule check must not turn into a confirmed outage.
- `port conflict` requires same host binding/IP + protocol + port with overlapping listeners, not merely same container port across different addresses.
- Missing bind path must distinguish a stopped pool from an absent directory and from a Docker named volume.
- Invalid mounted device requires verified device context; don't guess based on path name.
- Cross-container dependency inferred from a conventional default must be marked as hypothesis, not observed.

## UI report requirements

Heading: selected component and scenario. Cards: observed affected, inferred affected, warnings, data freshness. Detail rows: affected resource, evidence-backed path, propagation mechanism, confidence and assumption. Provide preflight checklist and export. Risk badge always accompanied by textual explanation. Clicking source evidence should show its collector origin and observation date, not sensitive raw environment.

## Golden acceptance cases

- `cache_apps unavailable` → exact direct container appdata mounts; propagated explicit service dependencies; VM disk consumer; no claim backup is good.
- `bridge network reconfigured` → containers attached to bridge, plus explicit dependent services. Does NOT create all-to-all service dependencies.
- `MariaDB update` → direct verified consumer only where evidence exists. Inferred users stay flagged.
- `Pi-hole removed` → explicitly declared DNS service flagged; unrelated VPN route not guessed.
- `path rename` → precise bind mount destinations and template remediation warning without auto-edit.
- `VM migration` with unresolved `/mnt/user/domains` → assessment includes unresolved backing and stops short of saying safe.

**Phase completion gate:** all golden cases pass, output does not claim certainty, scenario semantics are documented and tested, and no host mutation API exists.
