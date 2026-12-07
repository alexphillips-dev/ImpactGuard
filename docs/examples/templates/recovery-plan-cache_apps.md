# EXAMPLE ONLY — manual recovery plan: cache_apps NVMe replacement

**Source:** synthetic ImpactGuard fixture. **Not a validated procedure for a real array or filesystem.**

- Target: `pool:cache_apps`
- Scenario: planned pool migration/replacement
- Evidence: synthetic graph only; 12 potentially impacted resources in example snapshot
- Snapshot date: 2026-10-15 08:00 UTC (synthetic)
- Readiness: **UNKNOWN** (no restore drill evidence)
- Status: **NOT APPROVED FOR EXECUTION**

## Stage A — preflight (no host mutation)

- [ ] Verify actual pool identity, filesystem type, device topology, serial and replacement plan using supported Unraid tools.
- [ ] Confirm array/pool health and backing storage, snapshots, active mover jobs and free space.
- [ ] Export an up-to-date, redacted ImpactGuard inventory and configuration snapshot.
- [ ] Inventory all appdata direct mounts, VM disk sources, named volumes, networks and explicit application endpoints.
- [ ] Confirm the actual pool contains every listed path. Do not assume `/mnt/user` paths are on one device.
- [ ] Confirm current, readable, off-pool backups and verify a test restoration for applicable data sets.
- [ ] Note a planned maintenance window and expected interruption to users.
- [ ] Capture stop/start service dependencies and validation owner.

**STOP IF:** any targeted path/pool ownership is unresolved, backups are missing or unverified for destructive work, critical files are still in use, or array/pool state is unhealthy.

## Stage B — manual maintenance planning

- [ ] Choose the vendor-supported migration/replacement procedure for this actual filesystem and pool topology.
- [ ] Obtain operator approval and a rollback strategy, independent of ImpactGuard.
- [ ] Follow Unraid's official maintenance guide for the exact target hardware/software.
- [ ] Do **not** run commands from this example document as an automated script.

## Stage C — post-maintenance validation

- [ ] Verify pool mounts and ownership and correct volume path mapping.
- [ ] Verify databases start and respond, Plex mounts are readable, reverse proxy targets resolve, DNS works, and all VMs locate disks.
- [ ] Check actual application health and known-good test flows; validate external endpoints only as authorized.
- [ ] Capture another graph and diff intended vs unintended changes.
- [ ] Record downtime, defects, recovery results, and keep the rollback checkpoint until verified stable.

## Stage D — rollback conditions

If pool is absent, database corruption is suspected, data appears incomplete, or services fail validation: stop further maintenance, preserve pre-change drives and backups, use the verified rollback process for the exact topology. Do not infer parity guarantees VM/application restore viability.

**Audit record:** Operator ___ / Approval ___ / Change window ___ / Snapshot ID ___ / Backup drill ID ___ / Validation owner ___
