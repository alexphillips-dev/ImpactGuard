# Phase 4 — Recovery readiness and guided repair planning

**Outcome:** ImpactGuard produces reviewed, operator-executed restoration plans and clearly distinguishes backup evidence from verified restoration. No one-click destructive actions.

## Development preview catalog

Run `impactguard recovery -fixture <snapshot> -node <node-id>` to see the current `scope_id`. Use `-catalog <file>` to evaluate a local JSON evidence catalog. The file is read for that command and is kept outside browser uploads.

The catalog contains `schema_version: "1.0"` and a `records` array. Each record has `scope_id`, `artifact_sha256`, RFC 3339 `backup_at` and `readable_at`, and `independent_failure_domain`. An optional `restore_drill` has its own `scope_id`, `artifact_sha256`, `completed_at`, `result` and `validation`. Omit the drill when there is none. Matching tested evidence requires a `passed` result with a validation description and exact scope and digest. A blank or whitespace-only description leaves a readable independent backup unverified. Use the exact documented JSON field names and provide each field once. The preview treats backups older than 30 days as unknown. These records represent operator evidence of the exercise and artifact.

Recovery assesses a complete impact scope from an inventory less than 15 minutes old. Relevant sources must have current observations when their observation times are recorded. Stale, future-dated, incomplete, or abbreviated inventory leaves readiness unknown. A coverage gap outside the selected scope can coexist with verified evidence for that scope.

The scope fingerprint includes observed relationships, recorded workload network prerequisites, Docker mount destinations and access modes, and libvirt disk targets when available. Matching active and saved VM disk and network assignments keep the version 2 fingerprint. When either mapping differs, a version 3 scope binds the drill to the corresponding live and next-start mappings. Existing version 3 disk fingerprints stay valid when the network definitions agree. If ImpactGuard cannot establish the persistent VM's next-start definition, readiness stays unknown. Review a changed scope and validate the drill against that configuration before updating the catalog. The catalog still uses schema version `1.0`.

The WebGUI shows the same manual ordering and checkpoints from the snapshot and reports readiness as unknown. Catalog evidence is evaluated only for the CLI command that reads it.

## Readiness definitions (non-negotiable)

| Status | Sufficient evidence | Meaning |
|---|---|---|
| `verified_restore` | Successful, timestamped restore drill of relevant artifact + validation criteria | Restored in a test context under stated assumptions |
| `backup_present_unverified` | Backup catalog, manifest and readable artifact, no successful drill | Backup exists; recoverability unproven |
| `missing` | Collector checked authoritative backup inventory and found no coverage | No matching backup record found for tested source |
| `unknown` | Collector unavailable, stale, no trusted manifest, or check incomplete | Cannot make a claim |
| `not_applicable` | Readiness does not apply to this kind of component | Not part of backup evaluation |

**A file, plugin, or schedule being present is not proof of a recoverable backup.** Parity is not a backup. A backup placed on the same failing pool may not protect against that pool failure. NVMe snapshots alone may share a failure domain with their source.

## Recovery catalog inputs (passive)

- Imported user-maintained manifests (JSON/YAML via an approved parser, schema validated).
- Supported backup tool metadata *after API validation*; do not invent plugin-specific APIs.
- Operator-provided test records with artifact hashes, backup timestamps, test location, restored scope, start/end, validator output and redaction.
- VM definition export checks and storage inventory.
- Optional documented manual plan recipes per app type, versioned and reviewable.

Do not scan backup archives' internal secrets by default. Prefer hashes, manifests, aggregate sizes and timestamps.

## Checklist generation algorithm

1. Identify target change and scenario; lock the referenced graph snapshot.
2. Traverse affected dependencies to find services, containers, VMs, pools and networking prerequisites.
3. Compute restore/start order using topological ordering of observed dependency edges; detect SCC/cycles and **request manual resolution** rather than invent an order.
4. For each component, list: current configuration evidence, backup status, prerequisites, estimated interruption category (qualitative), operator checkpoint, manual steps and verification commands **as non-executable text only**.
5. Add restore strategy branches: safe if verified / caution if unverified / stop and escalate if missing or unknown for destructive operations.
6. Generate rollback guidance, including configuration snapshot location, original mapping record and ways to validate successful cutover.
7. Export Markdown/JSON/PDF only if requested; make sensitive data redaction a user-selectable control, with redacted default.

## Example — replacing cache_apps NVMe (high level)

**Preflight:** Confirm exact device identity and pool mapping; inventory direct container mounts and VM vdisks; note share storage policy and mover status; verify backups are off the affected failure domain and test restore scope; assess network/service interruptions; record current snapshot and exact path mappings.

**Operator maintenance:** Schedule downtime, gracefully shut down impacted services using Unraid controls, preserve data and pool identity as appropriate for selected filesystem and drive setup, migrate/restore with vendor-approved procedures, then verify mountpoints and file permissions. ImpactGuard does **not** execute these steps.

**Validation:** Verify storage mounts, container templates and path mappings, DB and proxy connectivity, Plex libraries, VM disk visibility, application checks and external access. Capture post-change snapshot and compare expected differences.

**Rollback:** If validation fails, stop further changes, preserve original data/drive (if available), restore documented configuration mappings or backups, and validate services. Never assume a parity rebuild or filesystem repair is a substitute for restored application data.

## UI details

Recovery readiness scorecard per component, backup freshness and tested/untested badge, prerequisites grouped by service, ordered checklist with checkboxes for operator tracking, “Unknown / not yet verified” state, “Stop/abort if” conditions, source citations, export controls. Include explicit banner **“Guidance only — no changes performed.”**

## Tests / release gate

- File existence alone cannot yield `verified_restore`.
- Successful restore of different container or older path does not confer readiness to target.
- Circular service dependencies trigger manual-intervention state.
- Missing last-good snapshot blocks risky rollback claim.
- No checklist button calls Docker/ZFS/libvirt mutation methods.
- Offline operation works; operator can export and review plan before any maintenance.
- At least one disposable lab restore exercise manually follows the generated checklist end to end.

**Phase gate:** readiness semantics audited, robust plan generation and no destructive automation.
