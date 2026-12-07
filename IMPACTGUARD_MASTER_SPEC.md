# ImpactGuard — master specification and development charter

**Know what breaks before it breaks.**

## 1. Goal

Build a native-integrated, offline, evidence-based Unraid change impact and recovery planning tool for administrators with multiple Docker containers, storage pools, VMs and shared services. The product answers: “If I change, remove, update, migrate, or lose this resource, what else might be affected, and what do I need to verify before taking action?”

It does not run maintenance operations. It must never claim that a dependency automatically guarantees downtime or that a backup is recoverable without evidence.

## 2. Deliverable boundaries

- **Now (0.1):** runnable Go development demo (UI, graph, reverse BFS, source evidence, Docker CLI metadata prototype, synthetic fixtures and tests).
- **Phase 1:** authoritative Docker, network, storage, share and libvirt discovery; normalized graph and source coverage.
- **Phase 2:** scenario-aware impact simulation, configuration validation, verified/inferred path explanations and preflight blockers.
- **Phase 3:** snapshot history, semantic configuration diff and suspected-outage correlation with provenance and privacy-safe retention.
- **Phase 4:** backup/restoration evidence catalog, recovery readiness states, prerequisite-ordered manual plans and rollback guidance.
- **Release:** authenticated Unraid 7 plugin packaging after lab security testing; Unraid 8 SDK adapter only after vendor tooling is publicly documented.

## 3. Core architecture

```text
unraid7/unraid8 UI adapter
       |
authenticated local API / IPC  (not yet implemented)
       |
   analyzer ------- history/diff ------- readiness engine
       |                 |                      |
       ---------------- normalized graph -------
                          ^
       read-only source collectors (Docker/GraphQL/storage/libvirt)
```

Layer the collectors and WebGUI integration so that Unraid OS changes do not rewrite the graph engine. A zero-external-dependency Go prototype simplifies local development; production auth/permissions and packaging are specifically a release blocker.

## 4. Dependency semantics

Directed link `A -> B` means **A depends on B**. Pool B fails → candidate affected A is found through reverse traversal. A user-defined known link can be observed; an assumed integration must be inferred and show its justification. Two apps attached to one network do not automatically depend on each other. `/mnt/user` is a virtual share, not the name of a pool. An unavailable collector makes the answer partial/unknown, not safe.

## 5. Example

For `pool:cache_apps`, an inventory may show Radarr/Sonarr/MariaDB/other container appdata, a VM disk and upstream service consumers. ImpactGuard reports *potentially affected resources*, evidence path and verification steps, without moving appdata or stopping anything. No backup is verified unless its scope has a successful restore drill. The included homelab fixture is synthetic.

## 6. Engineering and quality charter

Read `AGENTS.md`, implement `IG-001...IG-021` in `docs/IMPLEMENTATION_BACKLOG.md`, and honor safety testing. No assumed APIs; version-specific integration validated with vendor docs and real host. All steps must include regression tests, schema updates, output provenance, auth/secret review and clear blocked statuses. Performance goals are targets until measured.

## 7. Read these for complete instructions

- Product requirements — `docs/product/PRODUCT_REQUIREMENTS.md`
- UX wireframe and design tokens — `docs/product/UX_SPEC.md`
- Architecture/data model/dependency rules — `docs/architecture/`
- Exact execution detail for phases 1 to 4 — `docs/phases/`
- Security and privacy — `docs/security/`
- QA/test matrix — `docs/testing/TEST_PLAN.md`
- Current Unraid versions/API documentation — `docs/integrations/UNRAID_COMPATIBILITY.md`
- Example reports/backup manifests/plans — `docs/examples/`
- Codex kickoff prompt — `CODEX_START_PROMPT.txt`, `docs/START_HERE_CODEX.md`

## 8. Definition of successfully released v1

An operator on a tested supported Unraid release can install the plugin safely, use authenticated WebGUI to view coverage, select a resource, see evidence-backed impact by scenario, inspect config history and recovery readiness, export a plan, and uninstall/upgrade without altering the storage/containers/VMs. The security/compatibility test matrix must pass on real lab servers. Any uncovered source clearly changes the answer to uncertain/partial.

**Archive status:** product/specification-complete for planning, not feature-complete production code. Work begins at IG-001.
