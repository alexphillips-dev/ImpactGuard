# Implementation backlog — ordered executable tasks

**Status legend:** `[x]` actually exists and has automated tests; `[ ]` planned. A document is not implementation. Do not skip acceptance criteria or advance a task merely because adjacent scaffolding exists.

## Foundation and Phase 1: inventory discovery

### IG-001 — Graph contract hardening (first Codex task)
- [x] Add schema-driven validation against `schemas/graph.schema.json` in CI (Go implementation can remain stdlib; use isolated test tooling if a library is needed).
- [x] Define and test stable identity, duplicate edge merging, evidence timestamps, canonical sorting and rejection of unknown fields until a schema migration is available.
- [x] Add fixture tests for missing target, missing evidence, invalid confidence, cyclic dependency, ambiguous paths, mixed collectors and 1,000+ nodes.
- [x] Reject unpaired Unicode surrogates and round-trip the exact 10 MiB graph through the API and native collector transport.
- **Accept:** all existing tests pass; a bad graph cannot reach analyzer or UI; all errors are actionable.

### IG-002 — Core API contracts and errors
- [x] Versioned responses, structured errors with request IDs, and query bounds.
- [x] Stable `GET /api/v1/status`, `/graph`, `/components`, and `/impact` schemas.
- [x] Snapshot identity and freshness on impact reports. HTTP analysis runs no host collection.
- **Accept:** OpenAPI contract tests match implementation; invalid input returns JSON 400 with safe messages.

### IG-003 — UI architecture and accessibility
- [x] Frontend modules, search and type filters, freshness alerts and expandable evidence.
- [x] Follow the Unraid WebGUI language and bundle complete interface catalogs, full sentence templates, and locale-specific plural forms.
- [x] Keyboard graph and directional list alternative. Chromium tests cover 320/768/1440 px.
- [x] Chromium workflows and JavaScript-disabled fallback, using the browser protocol without an application dependency.
- [x] Focus the map on one component, inspect evidence, highlight scenario paths, and browse categories from the same workspace.
- [x] Display all captured direct and indirect dependents and prerequisites automatically, including diagrams above the old display limits.
- [x] Use Unraid's active Black, White, Azure, or Gray theme throughout the WebGUI workspace. Cover native theme selection, neutral surfaces, and standalone light/dark mode in Chromium.
- [x] Hide Aurora's injected page heading on the native ImpactGuard page when Aurora's enhancements are active.
- [x] Render the native Dashboard summary tile through the WebGUI's PHP path and keep the Dashboard heading visible under Aurora.
- [x] Distinguish container, storage path, network, share, pool, and disk titles with theme-aware colors and readable text labels.
- [x] Render the SVG on the ImpactGuard entry across the native top bar and sidebar using scoped WebGUI navigation styles.
- [x] Keep diagram zoom inside a fixed viewport, support mouse and touch dragging with live edge geometry, and support keyboard panning and card movement.
- [x] Group List relationships by direction and distance from the selected component, with evidence from each row.
- [x] Browse captured inventory in System overview with type filters, search, and direct relationship counts.
- [x] Join solid and dashed relationship lines to the center of each arrowhead base.
- [x] Allow manual diagram zoom up to 300% while capping automatic framing and Fit at 113%.
- [x] Give the diagram more vertical space on desktop and phones and reserve more desktop width for the canvas.
- [x] Hide displayed results by resource type and confidence in Diagram, List and affected components while retaining full analysis and export.
- [x] Keep the Hide results menu readable under native WebGUI font sizing and within narrow viewports.
- [x] Compact the automatic diagram layout and refit when filters change its visible cards.
- [x] Group large direct neighborhoods by resource type around the selected component and wrap dense layers in deeper diagrams, including Planner and full-map PDF overviews.
- [x] Group the displayed diagram styles in an interactive legend and highlight matching connectors and Planner markers. Report components hidden by relationship, confidence, or result filters.
- [x] Separate evidence identity, captured component facts, direct relationships, recorded observations, and source coverage in the inspector.
- [x] Show Unraid’s cached Docker artwork on container cards and keep column headings in List view.
- [x] Render full storage paths and component names on one line, with layout, connections, and Fit based on each card’s width.
- [x] Group live and configured network observations by verified endpoints across Diagram, List, Planner, and PDF with distinct patterns and source evidence. Show a uniquely matched saved Docker template on the installed component.
- [x] Group installed Docker mounts and saved-template assignments for the same path while preserving both records in the inspector, Planner, and reports.
- [x] Reconcile the diagram inspector when an explicit filter hides its selection.
- **Accept:** no graph element relies on color alone; no user-supplied string enters `innerHTML`.

### IG-004 — Docker collector hardening
- [ ] Read running AND stopped container configuration; verify actual and desired network attachments separately.
- [x] Bounded Docker collection, partial inspect handling and unavailable-source reporting.
- [x] Full Docker IDs and an allowlisted template excluding environment, labels, credentials and logs.
- [x] Capture local user templates separately from installed containers. Compare supported path, port, and network settings and represent saved-only settings without introducing live impact edges.
- [x] Read Unraid Docker image/directory intent and verify active engine backing with local mount evidence. Link installed containers only with a complete current Docker inventory.
- [x] Re-inspect workloads affected by observed Docker runtime events and fall back to a complete source capture when a targeted update cannot be reconciled.
- [x] Reconcile same-name Docker network references using the current read-only Engine inventory. Preserve distinct network IDs and record references to absent IDs.
- [x] Preserve case-sensitive custom network names in saved Docker templates.
- **Accept:** sanitized real lab capture plus fixture tests; at least 2 containers with shared network and **no peer edge**.

### IG-005 — Storage/path collector (critical correctness item)
- [ ] Build authoritative pool / array / share inventory adapter; verify actual data source version-by-version.
- [ ] Separate named pool, filesystem, device, user share, cache settings, mover policy, direct mount and path binding.
- [ ] Handle `/mnt/user`, `/mnt/user0`, `/mnt/<pool>`, `/mnt/diskN`, absent paths, symlinks, Btrfs/ZFS and unmounted pools.
- [x] Emit `hosted_on` only with Unraid and kernel evidence. Keep virtual and unresolved paths separate.
- [x] Parse long and escaped Linux mount records within fixed bounds. Report sanitized failure reasons and require unambiguous current evidence for direct paths.
- [x] Keep physical verification available for unrelated mounts when a deleted or namespace-relative filesystem root has a trustworthy mount point.
- [x] Verify the exact Unraid mapper device for encrypted XFS array disks. Export sanitized counts for why paths could not be verified.
- [x] Verify configured exclusive user-share paths against the live share symlink and the backing pool mount. Preserve the logical share relationship.
- [x] Show possible backing for a regular `/mnt/user` entry when Unraid reports one location and the direct path and mount agree. Preserve share-level classification and export only the aggregate count.
- [x] Recognize Unraid 7.4.1's `/mnt` self-bind after verifying the original root and the parent of each direct storage mount. Ignore unusable records with a known mount point outside the storage hierarchy.
- [x] Record fixed share-level reason codes for the first failed backing check. Preserve the distinction between multiple locations, unavailable metadata, and an unverified direct path.
- [x] Verify each reported exact-entry backing candidate within a capture budget and show share placement and Mover policy separately. Recognize covering SMB, NFS and supported local mounts, managed symlink targets and the existing parent of a missing path.
- [x] Verify regular file locations under configured user-share paths within a separate capture budget. Preserve bounded aggregate evidence across the snapshot and show positively verified file impact for a simulated pool outage.
- [x] Share one identity for Docker bind and volume references to the same exact local path while retaining each mount relationship and its evidence.
- [x] Capture supported ZFS and Btrfs topology, mounted array emulation, and bounded observations from Unraid's existing SMART cache.
- [x] Match valid Unraid pool names containing punctuation and verify supported encrypted Btrfs backing through mounted filesystem and device-mapper evidence.
- [x] Preserve last-good disk inventory when current array mounts contradict the census, and verify encrypted EXT4 through supported mapper evidence.
- **Accept:** test cache_apps and cache_data, multi-pool share, share with mover, symbolic link; no false pool attribution.

### IG-006 — Libvirt VM collector
- [ ] Read-only VM domain metadata; parse disks, backing chains, virtual networks and auto-start without changing libvirt state.
- [ ] Validate domain IDs, offline VMs, escaped XML, missing disk path, RBD/network volumes; do not fetch guest credentials.
- [x] Distinguish explicit VM Manager disablement, local service failures, timeouts, and a successfully enumerated empty inventory.
- [x] Re-inspect VM definitions identified by libvirt events, with full inspection on insufficient evidence.
- [x] Reconcile live-only VM device changes and limit history comparisons to shared definition evidence.
- [x] Distinguish saved assignments from live dependencies when a VM changes state during inspection.
- [x] Record live and next-start dependencies for running persistent VMs and keep the roles distinct in maintenance and history.
- **Accept:** fixture VM vdisk on cache_apps is found; VM under `/mnt/user/domains` remains ambiguous pending share resolution.

### IG-007 — Unraid native API adapter
- [ ] Negotiate GraphQL capabilities through documented schema/introspection for exact tested version; avoid hardcoded unverified queries.
- [ ] Use scoped read permissions and local secret store; no key in logs, snapshots or browser.
- [ ] Gracefully fallback to approved local collectors, report source coverage and distinguish duplicates.
- [x] Optional native Unix-socket status read with a private key and fixed queries for the three explicitly verified API versions.
- **Accept:** documented integration run on named 7.2+ versions, no secrets leak and no GraphQL mutation request.

### IG-008 — Scheduling, coverage and snapshot handoff
- [ ] Collector coordinator, deadlines, jitter, backoff, single-flight, cancellation, partial source status and staleness.
- [x] Retain complete source snapshots after partial refresh, and mark retained observations stale.
- [x] Publish generation-matched source caches and retain fresh direct storage evidence during a shares-only failure.
- [x] One capture request per native page load, manual refresh, server rate limiting, and separate privileged capture and unprivileged analysis processes.
- [x] Dismiss the temporary rate-limit notice once the retry window ends when saved inventory is available.
- [x] Coalesce native lifecycle, Mover, workload, configuration, device and network events, reuse unaffected verified sources, and expose updated captures through an authenticated activity feed.
- [x] Supervise foreground and background captures with a process deadline and preserve history warnings and rate limiting through the native task queue.
- [x] Retry incomplete native capture work with bounded backoff and replace stale watches when config directories move.
- **Accept:** simulated collector timeout leaves last-good data intact and flags it stale.

## Phase 2: preflight / scenario engine

### IG-009 — Scenario semantics
- [x] Separate failure, removal, update, migration, path change and network change.
- [x] Scenario-specific impact mechanisms, assumptions, and manual checks.
- [x] Show impact evidence, checks, recovery, warnings, and export controls directly in the report.
- [x] Preview a container stop or removal, pool outage, or disk failure or removal on a pinned capture. Reuse the diagram and list, show severed and uncertain links, and support Undo, Reset plan, and explicit capture rebasing.
- [x] Narrow Planner's component dropdown by captured resource type and keep the selection aligned with diagram navigation, Undo, and snapshot rebasing.
- [x] Evaluate ordered maintenance steps and plan comparisons on one pinned capture, with restart blockers and supported pool replacement forecasts.
- [x] Explain Planner outcomes with dependency paths and support a bounded file-placement recheck for a selected user-share path.
- [x] Evaluate supported abrupt pool-member failure scenarios and show observed array emulation. Hold back new verification claims during storage changes.
- [x] Carry verified pool file placement through an abrupt member failure and identify workloads with observed mounts that lose access to those files.
- [x] Qualify logical disk removal consistently in quick and ordered previews, separate conditional from blocked restarts, and display disconnected cumulative actions.
- [x] Check confirmed missing Docker networks and host-port occupancy in simulated step order. Keep explicit operations and fresh Docker blockers visible when storage evidence ages.
- [ ] Model proposed replacement paths and evaluate multiple staged changes together.
- **Accept:** changing port on proxy differs from failing cache pool; tables in phase spec pass.

### IG-010 — Dependency evidence engine
- [x] Add a bounded operator dependency catalog and a reader for explicitly supplied Caddy JSON for inferred application dependencies and proxy routes with source evidence. [Operator guide](integrations/OPERATOR_DEPENDENCIES.md)
- [ ] Expand optional configuration readers beyond explicitly supplied local sources.
- [ ] Confidence propagation, preferred evidence path, alternatives, confidence changes when evidence stale.
- [x] Return the exact visible hops of the preferred scenario path and retain the gap when detail is abbreviated.
- **Accept:** no dependency just because two containers share a network; inferred paths never labeled observed.

### IG-011 — Config lints and blockers
- [ ] Read-only checks for missing bind path, inconsistent volume permissions evidence (metadata only), port conflicts, missing required devices, missing Docker networks, VM disk absence, duplicate static IP (where authoritative).
- [x] Findings with rule IDs, severity, component IDs, available timestamped evidence and manual action.
- [x] Distinguish possible overlap with an unverified default Docker bind address from an observed overlap.
- [x] Surface confirmed missing workload paths and Docker network assignments in Findings, with current evidence and links to affected components.
- **Accept:** false-positive and partial-data cases in test matrix.

### IG-012 — Risk/freshness/coverage UX
- [ ] Calibrate severity with user-selected criticality and scenario; keep transparent non-probability language.
- [ ] Always show unknown coverage and changed-since-capture badge.
- [x] Display capture freshness and collection coverage independently. Scope preflight coverage and unknown risk to the selected component and scenario.
- [x] Require current scoped evidence for live conclusions and treat optional GraphQL enrichment independently of dependency coverage.
- [x] Reassess browser evidence when a saved capture ages or storage revalidation changes without a new snapshot ID.
- **Accept:** no 'safe' verdict when critical collector source unavailable.

### IG-013 — Export/share offline plan (read-only)
- [x] Browser-local JSON and Markdown report export with redaction by default.
- [x] Browser-local PDF of the active Dependency Map or Maintenance Planner view, including the displayed simulation and evidence.
- [x] Print-ready PDF reports with snapshot summaries, viewport and relationship tables, paginated technical evidence, and section bookmarks.
- [x] Give the exported diagram a dedicated landscape page and fit the current viewport to its available space.
- [x] Export the full filtered graph as a vector overview and detail pages with linked component and relationship evidence.
- [x] Export a Planner maintenance brief, aligned A/B outcomes, and a share-safe mode with report-local aliases and coarse evidence times.
- [x] Align each relationship observation with its evidence and time in the same PDF table row.
- [x] Match current-view PDF evidence to the visible connector geometry and include simulation legend markers and highlights.
- [ ] Include evidence timestamps, graph hash, source freshness and unknowns.
- **Accept:** deterministic report from the same snapshot/scenario.

## Phase 3: configuration history and correlation

### IG-014 — Durable local snapshot store
- [ ] SQLite schema/migrations, transactions, schema versions, retention by count/size/time; non-USB state path.
- [x] Dev preview has atomic JSON history with digest validation, retention by count and size, and an optional private directory through the CLI.
- [x] Keep bounded native history listings usable when retention cleanup has fallen behind.
- [ ] Atomic write + restore after reboot, corruption check, timezone-safe timestamps.
- **Accept:** power-loss simulation, migration tests, bounded storage.

### IG-015 — Semantic diff engine
- [x] Classify semantic resource and edge changes, ignore transient state, and suppress removals after incomplete captures.
- [x] Compare saved boot-local captures in the authenticated WebGUI and display coverage-related limits on removal claims.
- [x] Give boot-local history a dedicated workspace with automatic comparison, bounded before-and-after evidence, and navigation to current components.
- [x] Detect removal of Docker-owned port and mount configuration when Docker coverage is current across both captures.
- [x] Compare pool members using a complete census for the same pool and exclude runtime path verification from configuration changes.
- [x] Verify Docker removals against Docker's own coverage and reconcile exact storage path aliases across captures.
- [ ] Detect named-pool migration and Docker image/digest, mount and network changes.
- **Accept:** deterministic cross-order diff, no spurious change on collector order.

### IG-016 — Event correlation and timeline
- [ ] Combine health events, Docker state changes and snapshot diff windows; record assumptions.
- [ ] Return `suspected` rather than `caused_by` unless a verified causal proof exists.
- **Accept:** synthetic failure case points to relevant change with supporting evidence; coincidental change remains uncertain.

## Phase 4: recovery readiness and guided planning

### IG-017 — Backup and restore evidence catalog
- [ ] Passive catalog of manual backup manifests and supported backup tool metadata; status unknown until verified.
- [x] CLI catalog matches exact artifact SHA-256, dependency scope, location, timestamps, and successful drill results.
- [x] Require current scoped inventory and bind the versioned recovery scope to recorded mount configuration and start-network prerequisites.
- [x] Bind VM restore validation to the saved next-start disk configuration when it differs from the active definition.
- [x] Bind VM restore validation to the saved network assignments when they differ from the live attachments.
- **Accept:** backup exists but not tested → `backup_present_unverified`, not `verified_restore`.

### IG-018 — Guided recovery plans and safe approval model
- [ ] Render dependency-ordered manual steps with prerequisite checks, downtime notes, verification, rollback checkpoint and explicit abort conditions.
- [ ] Export signed plan/report checksum; audit who generated plans (authenticated integration only).
- [x] Manual checklist with unresolved-order warnings and no storage or workload operations.
- **Accept:** cache pool plan warns about moving appdata and checks restores; never offers one-click format/destroy.

## Release engineering & integration

### IG-019 — Unraid 7 native adapter and packaging

- [x] Show the ImpactGuard shield and description in Unraid’s installed Plugins list using package-owned assets.
- [x] Use the same shield artwork in the ImpactGuard sidebar.
- [ ] Authenticated WebGUI integration, permissions, read-only backend isolation, CSRF posture, secure same-origin proxy.
- [x] Dev package uses the native authenticated PHP gateway, fixed local worker, privilege drop and versioned browser assets.
- [x] [Issue #1](https://github.com/alexphillips-dev/ImpactGuard/issues/1) — Preserve analysis reads through private installation directories and test the privilege drop before watcher startup.
- [x] Register ImpactGuard in the native main navigation and use the same route for the plugin launch link.
- [ ] `.plg` + package checksum/signature, safe upgrade/uninstall, boot/persistence, offline reinstall, lab verification.
- [x] Dev manifest uses SHA-256 and has isolated vendor lifecycle coverage. Live host qualification remains pending.
- [x] Preserve runtime and rollback data when installed package records conflict with the manifest, and verify the packaged manifest and executable against source in CI.
- [x] Recover the inventory watcher after a failed same-version reinstall or failed removal when a verified package can be restored or the installed files are intact.
- [x] Preserve plugin files and watcher state when removal finds an orphaned installation without a package record.
- **Accept:** fresh install/uninstall and upgrade tested across supported Unraid versions, no public unauthenticated listener.

### IG-020 — Hardening and distributable beta
- [x] Route manual capture through the private ImpactGuard path and admit authenticated read and refresh workers with fixed, child-held limits.
- [x] Restrict native readers with mount, PID, capability, and syscall controls, and read Btrfs topology through the verified mount descriptor.
- [x] Require matching host mount provenance for live storage conclusions, reject malformed proof and JSON, and require meaningful restore validation.
- [x] Separate storage refresh progress from evidence availability in the native activity banner and preserve Planner's proof checks.
- [x] Distinguish a verified missing path from an unverified mount in opt-in native alerts.
- [x] Preserve verified alert comparisons through incomplete captures and retry failed Shares inventory independently.
- [x] Separate development write commands from the native build, enroll private history explicitly, and verify signed installer, package, and rollback bytes with an external trust anchor.
- [ ] Vulnerability scan, permission audit, filesystem write audit, memory/CPU benchmarks, stress and fuzzing.
- [ ] Support matrix, recovery guide, changelog, reproducible builds, rollback package.
- **Accept:** all release gates in `docs/testing/TEST_PLAN.md` pass in disposable lab.

### IG-021 — Unraid 8 SDK adapter (deferred)
- [ ] Once SDK manifests and permissions are publicly documented, create version adapter without rewriting analysis core.
- [ ] Support native Compose resources if the official API exposes them.
- **Accept:** authenticated plugin install, declared permissions, green Unraid 8 beta suite; never infer SDK behavior from announcements.

### IG-022 — Sanitized support diagnostics

- [x] Show a fixed worker failure code in the browser-only support file when native Diagnostics cannot run the analysis worker.
- [x] Show captured consumers beside missing paths and export anonymous, nonduplicated counts by workload category.

- [x] Restore stock Unraid runtime storage state discovery and expose per-path and per-template coverage issues only in the authenticated workspace.
- [x] Dedicated Diagnostics tab with preview, local JSON download, and a browser-only fallback.
- [x] Group the support file preview, metadata, and download. Keep refresh and browser activity in the sanitized export.
- [x] Invalidate the cached Diagnostics summary after a capture and reload it when Diagnostics is next opened.
- [x] Bind Diagnostics to the accepted capture, include pool members in sanitized counts, and preserve keyboard focus through map and inspector redraws.
- [x] Generate Diagnostics coverage, summary, and support data from one capture during concurrent refresh.
- [x] Show detailed data coverage in Diagnostics with a grouped system summary and a local snapshot status fallback.
- [x] Allowlisted runtime and inventory summaries, bounded refresh evidence, and recent browser operation outcomes.
- [x] Validate hostile inputs, empty and partial inventories, authentication boundaries, and real download redaction.
- [x] Export version 2 aggregate storage, topology, source, watcher, capture-scope, Planner, and browser workflow evidence with a locally validated privacy schema.
- [x] Invalidate cached support-file evidence at the first supporting source expiry and when the workspace reopens storage verification.
