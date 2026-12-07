# Roadmap and release planning

## Recommended release cadence (milestone-based, not promised dates)

**0.1 — Demo:** static UI, schema, graph, deterministic impacts, synthetic fixture and tests. **Current archive.**

**0.2 — Live inventory alpha:** Docker and host collectors on a disposable Unraid lab, provenance and per-source stale status. No native install until authenticated integration is available.

**0.3 — Impact alpha:** per-scenario rules, blockers, report exports and false-positive regression suite.

**0.4 — History alpha:** persistent redacted snapshots, semantic diff, correlation language and storage retention.

**0.5 — Readiness beta:** backup evidence catalog, manual recovery checklist, audited auth/installer and Unraid release matrix.

**1.0 — Stable candidate:** polished UX, performance and security review, production-safe installation with support matrix and upgrade/rollback testing.

**Unraid 8:** isolated SDK adapter only after vendor docs/release and lab verification.

## Product positioning

Primary phrase: **Know what breaks before it breaks.**

Secondary value: **See the dependencies. Validate the risks. Plan the recovery.**

Don't market this as a self-healing product or guarantee zero downtime. Claims should be anchored to tested functionality and measured false-positive/negative behavior.

## MVP pricing / distribution recommendation

Start as a locally installed plugin with no cloud subscription. User value relies on trust and verifiable correctness. Decide licensing and commercial model after end-user interviews and security review; no assumption of legal ownership/licensing is encoded in this starter.

## Risks requiring stakeholder decisions

- Whether to support 7.2 and 7.3 at initial beta or only a narrower tested matrix.
- How much per-application configuration scanning is acceptable versus user attestations.
- Where to persist data for flash longevity and reliability.
- Whether authenticated support exports may include sensitive hostnames/IPs.
- Whether a separate executable or an SDK-native service makes most sense on Unraid 8.
