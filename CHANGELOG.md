# Changelog

## 2026.12.18.02 — Restore inventory reads and report worker failures

The Dependency Map can load through a restricted installation path. The installer checks worker startup, and Diagnostics can identify a failed worker in a browser-only support file. This release also includes updated installation guidance and issue forms. See the [release notes](docs/releases/2026.12.18.02.md).

## 2026.12.18.01 — Restore analysis reads under private directories

The Dependency Map can load when a parent installation directory is restricted. Installation now checks worker startup, and Diagnostics can report a sanitized failure code. See the [release notes](docs/releases/2026.12.18.01.md).

## 2026.12.10.01 — First stable release

ImpactGuard is available on the stable Unraid channel with the Dependency Map, Maintenance Planner, History, Findings, Diagnostics, and evidence-backed reports. See the [full release notes](docs/releases/2026.12.10.01.md).

## 2026.12.09.21 — Restore the Unraid Dashboard tile

The Dashboard renders the ImpactGuard inventory tile correctly. Aurora heading suppression applies only on the ImpactGuard tab. See the [release notes](docs/releases/2026.12.09.21.md).

## 2026.12.09.20 — History and Findings workspaces

History compares saved captures with before-and-after details. Findings shows confirmed missing workload paths and Docker network assignments with affected components and evidence. See the [release notes](docs/releases/2026.12.09.20.md).

## 2026.12.09.19 — Reconcile storage evidence and simulate Docker restarts accurately

Disk inventory stays available when running mounts disagree with Unraid’s disk list. Planner checks missing Docker networks and occupied ports in step order. History, the map, and sanitized Diagnostics preserve the freshness of their evidence. See the [release notes](docs/releases/2026.12.09.19.md).

## 2026.12.09.18 — Verify storage, VM, and Planner evidence through changes

History preserves the last disk inventory during incomplete reads, VM restore verification follows the saved network, and Planner keeps definite blockers while storage evidence changes. See the [release notes](docs/releases/2026.12.09.18.md).

## 2026.12.09.17 — Preserve trustworthy evidence through refresh and recovery

Storage failures preserve the last complete inventory, Planner checks real restart prerequisites, and restore verification follows a VM's next-start disks. Diagnostics and snapshot comparison stay consistent during refresh. See the [release notes](docs/releases/2026.12.09.17.md).

## 2026.12.09.16 — Reliability fixes across collection, Planner, and reports

Automatic capture retries incomplete work, and the workspace reassesses evidence when storage changes or a capture ages. This update also improves pool, Docker, and VM discovery, Planner and history accuracy, installer recovery, and diagram export. See the [release notes](docs/releases/2026.12.09.16.md).

## 2026.12.09.15 — Group matching Docker path connectors

A container’s installed mount and matching saved-template path now share one connector. Each record keeps its own evidence and remains available through relationship filters. See the [release notes](docs/releases/2026.12.09.15.md).

## 2026.12.09.14 — Interactive diagram legend

The diagram groups evidence, network, and Planner markers under the map. Select a legend item to highlight matching connections, and see which components the filters hide. See the [release notes](docs/releases/2026.12.09.14.md).

## 2026.12.09.13 — Group crowded dependency diagrams

Busy hubs arrange connected resources by type around the selected component. Deeper maps wrap wide layers into shorter columns, and PDF overviews use the same grouped layout. See the [release notes](docs/releases/2026.12.09.13.md).

## 2026.12.09.12 — Reconcile verified resource identities

Select one verified Docker network and see its live, configured, saved, and unconfirmed connections. Matched templates appear on their installed containers, and exact local path references share one card. See the [release notes](docs/releases/2026.12.09.12.md).

## 2026.12.09.11 — Show workloads that use missing paths

Storage path findings now show which captured workloads reference missing paths and link to those components. The sanitized diagnostics file counts missing paths by consumer category. See the [release notes](docs/releases/2026.12.09.11.md).

## 2026.12.09.10 — Group storage path findings by outcome

Diagnostics show each path’s status and separate entries that need review from matched share locations and paths outside physical verification. See the [release notes](docs/releases/2026.12.09.10.md).

## 2026.12.09.09 — Restore Unraid storage coverage

Read Unraid’s live disk and share inventory through its native runtime directory. Diagnostics identify storage paths and saved Docker templates that need attention. An intentionally disabled VM Manager has a distinct coverage status. See the [release notes](docs/releases/2026.12.09.09.md).

## 2026.12.09.08 — Align relationship evidence in PDFs

Dependency Map and Planner PDFs keep each relationship, evidence entry, and observation time on the same row. See the [release notes](docs/releases/2026.12.09.08.md).

## 2026.12.09.07 — Full-map, maintenance, and share-safe PDF reports

Export the current viewport or the full filtered map with vector diagrams, readable detail pages, and clickable evidence. Planner PDFs include a maintenance brief and the current A/B comparison. Share-safe PDFs replace names and paths with report-local aliases. See the [release notes](docs/releases/2026.12.09.07.md).

## 2026.12.09.06 — Full-page PDF diagrams

Dependency Map and Planner diagrams now get a dedicated landscape page, with the current viewport scaled to fit. See the [release notes](docs/releases/2026.12.09.06.md).

## 2026.12.09.05 — Temporary refresh notice

The inventory rate-limit notice now clears after the retry window when ImpactGuard can load a saved capture. See the [release notes](docs/releases/2026.12.09.05.md).

## 2026.12.09.04 — ImpactGuard branding and project README

Use the new shield in Unraid and the new project banner in the GitHub README. The README now covers the current plugin, installation, support, and screenshot slots. See the [release notes](docs/releases/2026.12.09.04.md).

## 2026.12.09.03 — Redesigned PDF reports

Export a print-ready Dependency Map or Planner report with a snapshot summary, readable diagrams, relationship tables, and bookmarks for technical evidence and simulation results. See the [release notes](docs/releases/2026.12.09.03.md).

## 2026.12.09.02 — Ordered maintenance planning and storage evidence

Build and compare maintenance timelines, inspect evidence behind each affected path, recheck file placement, and preview pool replacement and rebuild scenarios. See the [release notes](docs/releases/2026.12.09.02.md).

## 2026.12.09.01 — Storage activity banner

Clear the storage banner when a recheck ends, even if storage evidence is still incomplete. See the [release notes](docs/releases/2026.12.09.01.md).

## 2026.12.08.41 — Aurora heading detection

Detect active Aurora enhancements across versioned asset URLs and hide the injected heading on the native ImpactGuard page. See the [release notes](docs/releases/2026.12.08.41.md).

## 2026.12.08.40 — Aurora compatibility and safer inventory

Hide Aurora's injected duplicate heading, run refresh directly in ImpactGuard, and tighten storage verification, native reader isolation, and persistent history. See the [release notes](docs/releases/2026.12.08.40.md).

## 2026.12.08.39 — Detailed anonymous diagnostics

The support file adds anonymous storage and workload evidence, scoped capture and watcher detail, and browser, Planner, comparison, and PDF workflow outcomes. See the [release notes](docs/releases/2026.12.08.39.md).

## 2026.12.08.38 — Dependency Map and Planner PDF export

Download the current map or an active maintenance simulation as a PDF. See the [release notes](docs/releases/2026.12.08.38.md).

## 2026.12.08.37 — Remove the workspace badge

Removed the **Local workspace** badge from the ImpactGuard header area. See the [release notes](docs/releases/2026.12.08.37.md).

## 2026.12.08.36 — Hide results menu spacing

The Dependency Map filter menu has wider confidence columns and larger checkbox rows on Unraid. See the [release notes](docs/releases/2026.12.08.36.md).

## 2026.12.08.35 — Capture, evidence, and WebGUI reliability

Capture workers have a bounded lifetime, upgrades verify watcher readiness, and the package gate scans the shipped Go executable. History, Planner, and recovery use the available evidence at the correct scope. The WebGUI preserves keyboard focus, refreshes Diagnostics with inventory changes, and relays native task outcomes. See the [release notes](docs/releases/2026.12.08.35.md).

## 2026.12.08.34 — Trace cache disk loss to Docker mounts

Planner carries verified file placement through a cache disk failure that would take its pool offline. One-device Btrfs pools can establish the loss of their only member even when health counters are unavailable. See the [release notes](docs/releases/2026.12.08.34.md).

## 2026.12.08.33 — Native Unraid activity and storage health

Native events refresh affected inventory, and Planner uses observed storage topology and health for supported member failure scenarios. See the [release notes](docs/releases/2026.12.08.33.md).

## 2026.12.08.32 — Verified file impact in Planner

Pool outage previews distinguish files verified on the selected pool from uncertain share backing. See the [release notes](docs/releases/2026.12.08.32.md).

## 2026.12.08.31 — Planner toolbar spacing

The Planner aligns dropdowns and actions on wide screens and gives the panel the same inset spacing as the Dependency Map controls. See the [release notes](docs/releases/2026.12.08.31.md).

## 2026.12.08.30 — Planner resource type filter

Choose a resource type to narrow the Planner's Component dropdown. See the [release notes](docs/releases/2026.12.08.30.md).

## 2026.12.08.29 — Maintenance Planner

Preview how a container stop or removal, pool outage, or disk failure or removal would affect the captured dependency map. See the [release notes](docs/releases/2026.12.08.29.md).

## 2026.12.08.28 — Even spacing in Evidence details

Evidence fields use full-width rows with labels aligned above their values in Unraid. See the [release notes](docs/releases/2026.12.08.28.md).

## 2026.12.08.27 — Structured Evidence inspector

The Evidence pane separates component details, direct links, timestamped observations, and source coverage. See the [release notes](docs/releases/2026.12.08.27.md).

## 2026.12.08.26 — Compact filtered diagrams

The dependency diagram closes empty rows and fits the visible cards when filters change its layout. See the [release notes](docs/releases/2026.12.08.26.md).

## 2026.12.08.25 — Hide results by resource type and confidence

The Dependency Map can hide selected types and confidence levels in Diagram, List, and the affected-component rows. See the [release notes](docs/releases/2026.12.08.25.md).

## 2026.12.08.24 — Larger dependency diagram

The diagram takes up more of the screen, with a narrower Evidence column on desktop and a taller canvas on phones. See the [release notes](docs/releases/2026.12.08.24.md).

## 2026.12.08.23 — Storage and saved configuration discovery

ImpactGuard checks multiple user-share backing candidates, shows Mover placement, compares saved Docker templates, verifies Docker engine storage, and accepts optional operator dependency declarations and reviewed Caddy routes. See the [release notes](docs/releases/2026.12.08.23.md).

## 2026.12.08.22 — Searchable System overview inventory

System overview groups captured inventory by resource type, with search, direct-link counts, and one-click map navigation. See the [release notes](docs/releases/2026.12.08.22.md).

## 2026.12.08.21 — Relationship explorer in List view

List view groups direct and indirect prerequisites and dependents, displays complete resource names, and opens evidence from each relationship. See the [release notes](docs/releases/2026.12.08.21.md).

## 2026.12.08.20 — Impact reports with all sections visible

Potential impact shows its counts, evidence, preflight checks, recovery checklist, warnings, and download controls directly in the report. See the [release notes](docs/releases/2026.12.08.20.md).

## 2026.12.08.19 — Redesigned support file panel

Diagnostics shows the sanitized JSON filename, size, preview, and download together. Refresh and browser activity are included in the support file. See the [release notes](docs/releases/2026.12.08.19.md).

## 2026.12.08.18 — Inventory, recovery, and WebGUI reliability

ImpactGuard preserves verified storage evidence during partial captures, handles more dependency and port checks, and requires current matching inventory for verified recovery. See the [release notes](docs/releases/2026.12.08.18.md).

## 2026.12.08.17 — Data coverage and a redesigned System summary in Diagnostics

Diagnostics shows collector details and capture times alongside grouped environment, inventory, and storage information. See the [release notes](docs/releases/2026.12.08.17.md).

## 2026.12.08.16 — Clean arrow joins in the dependency diagram

Solid and dashed relationship lines join the center of the arrowhead base. See the [release notes](docs/releases/2026.12.08.16.md).

## 2026.12.08.15 — Shield logo in the ImpactGuard sidebar

The ImpactGuard sidebar shows the shield logo beside the plugin name. See the [release notes](docs/releases/2026.12.08.15.md).

## 2026.12.08.14 — ImpactGuard shield and description on the Plugins tab

Unraid’s installed Plugins list shows the ImpactGuard shield logo and a short description. See the [release notes](docs/releases/2026.12.08.14.md).

## 2026.12.08.13 — Resource colors in the dependency diagram

Container, storage path, network, share, pool, and disk titles use distinct colors that adapt to the active Unraid theme. See the [release notes](docs/releases/2026.12.08.13.md).

## 2026.12.08.12 — Unraid WebGUI language support

ImpactGuard follows Unraid’s language setting across the dependency map, reports, comparisons, and diagnostics. See the [release notes](docs/releases/2026.12.08.12.md).

## 2026.12.08.11 — Single-line labels on dependency diagram cards

Diagram cards extend to the right to fit the full storage path or component name on one line. See the [release notes](docs/releases/2026.12.08.11.md).

## 2026.12.08.10 — Show every dependency in the map

Open a component to see its captured direct and indirect dependencies and dependents immediately. See the [release notes](docs/releases/2026.12.08.10.md).

## 2026.12.08.09 — Closer zoom in the dependency diagram

The mouse wheel and Zoom in button can magnify the diagram up to 300%. See the [release notes](docs/releases/2026.12.08.09.md).

## 2026.12.08.08 — Full names on dependency diagram cards

Long paths and component names wrap inside cards so the complete label is visible. See the [release notes](docs/releases/2026.12.08.08.md).

## 2026.12.08.07 — Container artwork in the dependency diagram

The diagram removes the three column headings and displays the Docker tab’s cached artwork beside container names. See the [release notes](docs/releases/2026.12.08.07.md).

## 2026.12.08.06 — Pan, drag, and zoom the dependency diagram

Drag cards with live connections, pan the diagram, and zoom around the pointer inside a fixed viewport. See the [release notes](docs/releases/2026.12.08.06.md).

## 2026.12.08.05 — ImpactGuard navigation icon

The ImpactGuard entry in Unraid’s main navigation displays a shield SVG. See the [release notes](docs/releases/2026.12.08.05.md).

## 2026.12.08.04 — Follow the Unraid WebGUI theme

ImpactGuard uses the selected Dynamix Black, White, Azure, or Gray theme, with neutral panels across the workspace. See the [release notes](docs/releases/2026.12.08.04.md).

## 2026.12.08.03 — Dependency Map workspace

Browse focused dependencies, trace scenario impact on the map, inspect link evidence, and compare saved captures. See the [release notes](docs/releases/2026.12.08.03.md).

## 2026.12.08.02 — Recognize Unraid's storage mount layout

ImpactGuard recognizes Unraid's `/mnt` self-bind, reads stock SHFS location data, and limits mount-record coverage warnings to records that can affect storage. See the [release notes](docs/releases/2026.12.08.02.md).

## 2026.12.07.09 — Show possible backing for regular user shares

ImpactGuard can show a possible disk or pool dependency for a configured regular share path when Unraid reports one current location and the direct path matches. See the [release notes](docs/releases/2026.12.07.09.md).

## 2026.12.07.08 — Verify physical storage for exclusive shares

ImpactGuard can verify the backing pool for configured paths on Unraid exclusive shares. See the [release notes](docs/releases/2026.12.07.08.md).

## 2026.12.07.07 — Explain unresolved storage paths

Diagnostics counts why paths remain unresolved, and storage discovery recognizes the documented encrypted XFS array device for the matching disk slot. See the [release notes](docs/releases/2026.12.07.07.md).

## 2026.12.07.06 — Preserve storage coverage around unusual mount roots

ImpactGuard can verify unaffected direct paths when Linux reports a deleted bind-mount root or a namespace-relative filesystem root. See the [release notes](docs/releases/2026.12.07.06.md).

## 2026.12.07.05 — Capture inventory when opening ImpactGuard

The Unraid page requests one capture on load and updates Diagnostics after each capture. See the [release notes](docs/releases/2026.12.07.05.md).

## 2026.12.07.04 — ImpactGuard main navigation tab

ImpactGuard opens from its own tab in the Unraid WebGUI. See the [release notes](docs/releases/2026.12.07.04.md).

## 2026.12.07.03 — Storage and VM discovery coverage

See the [release notes](docs/releases/2026.12.07.03.md) for typed discovery reasons and scenario coverage.

## 2026.12.07.02 — Sanitized support diagnostics

See the [release notes](docs/releases/2026.12.07.02.md) for the Diagnostics tab and support bundle.

## 2026.12.07.01 — Native dev preview

See the [preview release notes](docs/releases/2026.12.07.01.md) for supported behavior and limits.

## 0.1.0 — 2026-11-04 (Codex starter)

- Added read-only local Go impact analysis service and CLI.
- Added normalized dependency graph with evidence and confidence labels.
- Added cycle-safe transitive impact algorithm and risk heuristic.
- Added partial Docker CLI metadata collector (containers, mounts, networks).
- Added responsive offline HTML/CSS/JS development UI.
- Added synthetic Unraid-like fixtures, regression/unit/API tests and QA checklist.
- Added phase-by-phase implementation documentation, AGENTS rules and architecture/security guidance.
- **Not** a production Unraid plugin; native integration/history/recovery remain planned.
