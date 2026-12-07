# Start here — Codex kickoff

## What you are inheriting

A Go analysis engine and native Unraid dev preview with local collectors, dependency analysis, preflight, boot-local history, and manual recovery guidance. Review the [release verification](integrations/UNRAID_DEV_PACKAGE.md), [backlog](IMPLEMENTATION_BACKLOG.md), and [traceability matrix](testing/TRACEABILITY.md) for the shipped behavior and remaining host-level gates.

**First action:** read `AGENTS.md`, `README.md`, `docs/architecture/ARCHITECTURE.md`, `docs/security/THREAT_MODEL.md`, and the top items of `docs/IMPLEMENTATION_BACKLOG.md`. Then inspect the actual Go code, tests, and sample UI. Never assume claims in markdown correspond to working features.

## Original starter prompt

This prompt describes the original handoff. Continue from the current backlog rather than restarting completed items.

> You are the senior lead engineer for ImpactGuard. First read AGENTS.md and all architecture/security/phase documentation. Inspect the existing code, cross-module dependencies, unit tests, fixtures, and API schema. Run the baseline test/validation commands and report verified results versus planned capabilities. Do not invent Unraid API fields or plugin lifecycle APIs. The entire project must remain read-only by default and evidence-backed. Begin with backlog item IG-001, not with a wholesale rewrite. Implement the smallest fully tested vertical slice, show exactly what was changed, note assumptions and integration risks, add regression tests, and update docs. Do not proceed to IG-002 until IG-001's acceptance criteria pass. Review input validation, secret redaction, graph direction, and shared-network false positives for every change. Explain any skipped checks; never claim deployment readiness without an actual Unraid lab run.

## Recommended early development loop

```bash
# verify current status
go version
go test ./...
go vet ./...
go run ./cmd/impactguard validate -fixture fixtures/homelab.json

# run first demo
go run ./cmd/impactguard serve -fixture fixtures/homelab.json

# explore impact output
go run ./cmd/impactguard analyze -node pool:cache_apps -scenario failure
```

## Questions Codex must resolve with evidence on real hardware

- Exact Unraid 7.2 / 7.3 / 7.4 GraphQL query fields and their stability (use introspection on the version under test).
- How to associate Unraid 7 host plugin permissions and WebGUI session/auth with a local analysis API; do not invent a trusted reverse-proxy path.
- WebGUI `.page` package layout and `.plg` installation/uninstallation behavior for supported point releases.
- Storage configuration metadata: array/share/pool mapping, Btrfs/ZFS identifiers, union/user shares, mover paths and current pool status.
- VM XML location, libvirt socket/API availability, domains, disks, NICs and safe read-only permissions.
- Docker live and configured state: stopped containers, templates, network attachments (including Unraid 7.4 multiple networks), update recreate behavior.
- Unraid 8 extension SDK and permission manifest only when vendor docs are released.

## Prioritized 30-day plan (illustrative, not a calendar promise)

| Milestone | Goal | Required evidence |
|---|---|---|
| Foundation | IG-001..003: graph and API contract hardening, fixture tests | Unit tests, schema validation, security review |
| Live collection | IG-004..008: Docker, host metadata, VMs, state/coverage | Redacted lab fixtures and version matrix |
| Impact correctness | IG-009..013: scenarios, confidence, explainability, preflight | Golden reports + false-positive negative tests |
| Beta readiness | IG-014..018: persistent history, recovery readiness design, authenticated UI adapter | Auth tests, retention tests, release gate |

Do not adopt these timeboxes as delivery commitments. Prioritize correctness over shipping dates.

## Practical PR report format

```text
Issue: IG-00X — <title>
Baseline: <existing verified behavior>
Implementation: <files, what changed and why>
Cross-impact: <collectors/model/analyzer/API/UI/storage/tests>
Verification: <commands run and actual outcomes>
Compatibility: <versions actually tested; unverified assumptions>
Security: <privileges, secrets, network, write surface>
Rollback: <revert or restore approach>
Open questions: <explicit blockers, no guesses>
```
