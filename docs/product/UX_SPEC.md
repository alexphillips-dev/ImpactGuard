# UI/UX design brief

**Style:** modern, restrained technical product, readable dark UI. Avoid crowded dashboards and false visual urgency. Make impact evidence the main interaction, not a sea of metrics. The runnable UI prototype lives in `internal/server/static/` and intentionally uses zero external JS packages.

## Core navigation (v1 target)

- **Impact Explorer:** selected component, scenario, blast radius and evidence (starter working prototype).
- **Infrastructure:** searchable resources, dependencies, last-seen source and collector coverage (Phase 1 expanded view).
- **Preflight:** change readiness, blockers, warnings and manual checks (Phase 2).
- **History:** timeline, before/after snapshots, relevant suspected outage changes (Phase 3).
- **Recovery:** backup/restore evidence and manual checklists (Phase 4).
- **Settings:** data refresh, retention, redaction, collection permission status and export (later).

## Detailed layout

Top bar: workspace host badge, data freshness, read-only state, version. Sidebar: only actual features enabled; future capabilities labeled planned. Overview shows component, dependency, observed/inferred totals. Left form selects resource, scenario and analysis. Main visual displays immediate graph neighborhood; avoid hairball when graph is large. Result area lists observed first, inferred second with path and evidence expansion.

## States that require design

- Empty host: “No resources discovered” with source coverage status, **not** “everything is safe”.
- Unavailable Docker: stale last-good graph with timestamp, warning and retry timing.
- Unresolved share: show ambiguous storage with manual guidance.
- Unknown backup: neutral warning, not green check.
- Missing evidence: report invalid source and avoid making outage predictions.
- Large graph: focus current node and immediate neighbors; offer text/tree alternative.
- Current scan incomplete: preserve snapshot while marking source partial/stale.
- High criticality: show likely downstream affected resources, not alarmist unrelated claims.

## Component interaction

Click a node → select component. Hover/focus → show name/kind. Evidence opens an accessible detail section with collector name, date and redacted observation. Critical and warning statuses must include text and shape, not color only. Exports default to redacted.

## Accessibility and responsiveness

WCAG 2.2 AA target (verify), keyboard controls and visible focus, semantic headings/landmarks, screen-reader output for graph edges, touch targets at least 44 px for key actions, preference for reduced motion, responsive single column at narrow viewport, no dependency on hover, virtualized lists for large inventories. Existing starter is a preview; it needs an explicit accessibility audit.

## Visual design tokens (starter)

- Background deep navy `#0e1521`; panels `#141d2c`; border `#253147`.
- Observed evidence teal `#6fd5c6`, inferred amber `#d3a66d`.
- Error red/pink only when meaningful; use muted neutral for unknown.
- Typography uses native/system fonts, no network downloads.
- Stats are descriptions of **discovered** resources, not claims about actual server total.

## Proposed wireframes

```text
┌─────────────────┬─────────────────────────────────────────────────────────────────┐
│ ImpactGuard     │ Workspace / Impact Explorer              Demo/Read-only          │
│                 ├─────────────────────────────────────────────────────────────────┤
│ Explorer        │ Know what breaks before it breaks                               │
│ Infrastructure  │ [Discovered] [Connections] [Observed] [Hypotheses]               │
│ Preflight       ├──────────────────────┬──────────────────────────────────────────┤
│ History         │ 01 Select component  │ 02 Dependency map                        │
│ Recovery        │ search...            │ nodes + arrows / focused neighborhood    │
│ Settings        │ scenario             │ observed ━ / inferred ┄                   │
│                 │ [Analyze impact]     │                                          │
│                 ├──────────────────────┴──────────────────────────────────────────┤
│                 │ 03 Potential impact    Risk heuristic label                     │
│                 │ Affected resources; classification; evidence paths              │
│ READ ONLY       │ Limitations / source freshness / unknown backup readiness       │
└─────────────────┴─────────────────────────────────────────────────────────────────┘
```

## UX mistakes to avoid

- Never write “8 containers will break” if graph only proves 8 mount relationships; say “8 potentially affected containers.”
- Never turn hypothesis into fact when multiple inferred hops exist.
- Never show “backup verified” without a matching successful restore record.
- Avoid hiding warnings behind accordion as the only place they appear.
- Never imply a confirmation button will perform a destructive action without a separate execution mode (not in v1).
