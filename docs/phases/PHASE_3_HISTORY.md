# Phase 3 — Configuration snapshots, semantic changes, outage correlation

**Outcome:** ImpactGuard can answer “what changed before this outage?” without equating coincidence with causality.

## Data capture design

- Source snapshots retain normalized redacted graph, host-local snapshot ID, collection start/end, version, per-source last success/error, canonical config hash and capture software version.
- Track **configuration state** (image digest, mount sources, network attachments, VM disk XML, pool mapping, share rules) separately from **operational state** (stopped/running, link up/down, temperature, SMART). This prevents irrelevant churn.
- On same data captured twice in differing sort order, hash must not change. On a real mount change, it must change.
- Keep source observation IDs / evidence versions so a diff can explain whether the config changed or the collector simply learned more.

## Persistence proposal (not yet in starter)

SQLite with WAL, prepared statements, migrations and explicit busy timeouts. Use persistent data on array/cache location chosen by operator or Unraid-approved plugin data path; **not constant writes to boot USB**. Proposed tables:

```sql
CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL);
CREATE TABLE snapshots (
  id TEXT PRIMARY KEY,
  created_at TEXT NOT NULL,
  source_version TEXT NOT NULL,
  config_hash TEXT NOT NULL,
  graph_json BLOB NOT NULL,
  coverage_json BLOB NOT NULL
);
CREATE TABLE events (
  id TEXT PRIMARY KEY,
  observed_at TEXT NOT NULL,
  category TEXT NOT NULL,
  component_id TEXT NOT NULL,
  snapshot_id TEXT,
  message_redacted TEXT NOT NULL
);
CREATE TABLE restore_evidence (
  id TEXT PRIMARY KEY,
  component_id TEXT NOT NULL,
  artifact_id TEXT NOT NULL,
  checked_at TEXT NOT NULL,
  result TEXT NOT NULL,
  validation_method TEXT NOT NULL
);
```

Treat this schema as a **design sketch**. Add foreign keys, indexes, field limits, migrations and transactions before implementation. Never persist raw tokens or environment values. Snapshot stored JSON may contain sensitive mount paths; restrict file owner and offer export redaction.

## Change types

- Container created/removed/renamed; image reference/digest changed.
- Volume source/destination/mode changed, mount disappeared, missing bind path.
- Network attachment added/removed; interface/MAC/IP changed where verified.
- Pool state/device membership/mountpoint changed; share storage policy moved.
- VM domain disk source, network interface or auto-start changed.
- Explicit dependency declaration or evidence provenance changed.
- Config changed versus transient runtime state changed — distinct timeline tracks.

## Correlation pipeline

1. Detect outage observation (supported event or operator-reported incident).
2. Find last known healthy window and relevant component graph.
3. Compare preceding snapshot(s) and operational events within a configurable window (e.g. 24 hours).
4. Rank candidate changes by dependency proximity, temporal proximity, evidence completeness, and mechanism match.
5. Show a *suspected contributing change* with evidence and alternative explanations; never silently label `root cause`.
6. Let operator annotate outcome to improve rule quality; annotations do not rewrite underlying evidence.

## Retention policy

Default proposal: one baseline/day, change-triggered snapshots when semantic config changed, and bounded history (e.g. 30 days or 250 snapshots or 100 MiB, whichever first). These are **proposed settings**, not implemented defaults. Support manual retention changes, export/import with integrity check and purge via authenticated UI once approved. Audit deletion and protect source snapshots from corrupt imports.

## Testing

- Snapshot idempotent across sorting and timestamps.
- Identical config but changed Docker uptime generates runtime event, not config diff.
- Crash mid-transaction leaves last-good snapshot readable.
- Collector unavailable doesn't turn all its nodes into 'deleted'.
- History doesn't store tokens, passwords or raw container environment.
- Restore after reboot, migration between schema versions, retention and disk-full handling.
- Correlation example correctly says `suspected` and includes alternative causes.

**Phase gate:** reproducible canonical diffs, retention/persistence tests, no security leaks and evidence-based change-to-incident output.
