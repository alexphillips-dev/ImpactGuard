# Diagnostics and support bundles

Reproduce the problem, then open **Diagnostics** in the same WebGUI page. Use **Reload diagnostics** to update the host summary if the tab was already open. **Preview support file** shows the JSON, filename, and size. **Download sanitized JSON** saves the displayed file locally. When the diagnostics endpoint cannot be reached, the panel offers a browser-only bundle that still includes the failed request categories and the page's recent workflow.

## Analysis worker failures

If inventory capture succeeds but the map stays unavailable, open **Diagnostics**. When the native analysis process fails during that request, its code appears in the status and in the browser-only download under `checks`. **Reload diagnostics** checks again. A successful retry clears the code.

| Code | Meaning |
| --- | --- |
| `worker_permission_denied` | Linux denied access during worker launch. |
| `worker_executable_missing` | The executable reference was unavailable at launch. |
| `worker_privilege_failed` | Linux rejected a privileged launch operation. The exact step is unknown. |
| `worker_start_failed` | Another launch error occurred. |
| `worker_timeout` | The worker exceeded its deadline. |
| `worker_terminated` | A signal terminated the worker. |
| `worker_exit_failed` | The worker exited unsuccessfully. |
| `worker_io_failed` | The parent could not complete the worker data exchange. |

The code describes this Diagnostics request. Other reads can fail independently. The parent omits raw errors, process output and local paths. Share the code and plugin version with support. Keep the snapshot and runtime directory private.

## What the download contains

| Field | Support data |
| --- | --- |
| `checks` | Fixed indicators for unavailable data, stale observations, incomplete storage coverage, recent capture failures, and pending storage validation |
| `server.environment` and `server.snapshot` | Plugin, Unraid, and Go versions when available, server operating system and architecture, capture freshness, coverage, warning categories, and relative age and size bands |
| `server.coverage` | Outcome by source, count of distinct fixed reasons, selected categorized source findings, and whether observations came from an earlier capture |
| `server.inventory` and `server.inventory_detail` | Aggregate topology and evidence quality, workload states and backing, storage path resolution, candidate and file checks, disk and pool health, redundancy, cached SMART state, share policy, and observed native API categories |
| `server.discovery.attempts` | Up to 24 boot-local attempts, newest first. Includes trigger, requested scope, target counts, elapsed-time bands, whether each collector scanned, reused observations, fell back, deferred, or retained a prior view, and whether history was saved. The journal can hold fewer attempts when its size limit is reached. |
| `server.runtime_detail` and `server.history` | Native watcher, Mover and event categories, capture cooldown, availability of expected runtime files, and history file counts. File presence describes metadata availability. History readers perform integrity checks when loading captures. |
| `browser.detail` | Page-local map view, filter categories, selection kind, Planner action and aggregate results, pin and rebase status, comparison state, live refresh transport, native task progress, PDF outcomes, request counters and timing bands, and recent workflow events and request failures |
| `browser.scenario` or `browser.last_scenario` | Current or last analysis with risk and coverage, counts by resource kind and finding rule, and aggregate recovery readiness and ordering counts |

Refreshes that reach the capture worker can leave an entry with no recorded completion. A browser-side request can also be rejected before a capture starts. See `recent_request_issues` for responses such as expired authentication, rate limiting, malformed replies, and timeouts. Workflow events cover the current page and retain at most 32 observations. Request-failure observations retain the latest 16, with successful polls recorded in the cumulative counters. **Reload diagnostics** reads the existing diagnostic state.

Use the `storage-path-resolution` reason to distinguish mount table access, read, size, parse and resolution outcomes. A direct path requires matching current Unraid inventory and kernel mount evidence. An exclusive `/mnt/user/<share>` path can be physically verified when its live symlink and mount records agree with a managed pool. For a regular `/mnt/user` path, ImpactGuard checks each reported location against the exact entry and its current disk or pool mount. A path can have more than one inferred backing edge and remains share-level. Descendants and existing workload mounts require their own checks. The `/mnt/user0` view remains share-level. [Unraid 7.4.1 File Manager uses `system.LOCATIONS`.](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/include/Browse.php#L158-L217)

**Saved Docker templates** shows how much saved configuration was read. **Docker engine storage** distinguishes configured storage from the active Linux mount. **Operator dependencies** appears when a catalog is present. The support bundle includes source outcomes and aggregate categories. Authenticated Evidence shows exact paths, settings, and relationship details.

Under **Data coverage**, open **Saved Docker template findings** for local filenames and rejection reasons and **Storage path findings** for individual statuses and backing evidence. **Needs review** highlights missing or unresolved entries and share paths with multiple backing locations. A matched Unraid share location describes the checked entry and remains share-level evidence. The sanitized support file includes aggregate template reasons under `server.coverage[].source_findings` and aggregate storage reasons under `server.inventory.storage_unresolved_reasons`. Both private lists use the current workspace capture.

Each missing path lists the captured workload or saved template references and links to those components in Dependency Map. A saved VM disk assignment identifies a path in the guest's next-start definition. The support file counts each missing path once under `server.inventory_detail.storage_paths.missing_path_consumers`. When multiple categories apply, the order is running container, container in another or unconfirmed state, VM (including saved disk assignments), stopped container, then saved template. A saved-template-only result requires fresh, complete Docker inventory. The export includes no path, component name, or identifier for these entries.

Captures containing the new template findings require ImpactGuard 2026.12.09.09 or later. After a manual downgrade to an earlier dev build, run **Refresh** to create a capture in the format that build accepts.

Planner uses capture-time file location counts for a simulated pool outage. The metadata check is limited to configured user-share paths with a pool backing candidate. It budgets up to 1,024 entries per capture, up to 128 per path, with a two-second scan budget. Evidence reports unique verified locations, multiple reported locations, unverified entries, and incomplete scans. Descendant filenames are omitted from the capture and support export. A verified file subset preserves the inferred backing classification of the whole share path. [Linux file descriptor mount IDs](https://www.man7.org/linux/man-pages/man5/proc_pid_fdinfo.5.html)

The `libvirt` reason distinguishes an explicitly disabled VM Manager, connection or permission failures, timeouts, and successful enumeration with zero VMs. Some incomplete captures retain older observations. Their coverage rows mark the evidence as stale and can show a reason from the latest attempt.

Linux can report a deleted bind-mount root or a filesystem root relative to a namespace. ImpactGuard uses the separate mount point to limit which paths are affected. A record whose known mount point is outside `/mnt` and its ancestors is outside storage coverage. When ImpactGuard cannot establish a record's scope, physical path verification is unavailable. Unraid 7.4.1 binds `/mnt` to itself during startup. ImpactGuard checks that bind against the filesystem root and uses its mount ID to verify direct disk, pool and SHFS children. [Linux mountinfo fields](https://man7.org/linux/man-pages/man5/proc_pid_mountinfo.5.html) and [cgroup namespace behavior](https://man7.org/linux/man-pages/man7/cgroup_namespaces.7.html).

**Unresolved storage paths** counts the first failed check for each distinct unresolved path in the capture. The fixed categories distinguish paths outside managed storage, unverified disks or pools, mount evidence gaps, and filesystem metadata failures. Earlier captures with unresolved paths can report an unknown reason. The counts contain no path or device identifiers.

Select a share-level path in **Dependency Map** to see its backing outcome. The support file tallies those reasons across the capture under `storage_paths`. This includes multiple reported locations, a missing location, unverified mounts, and disagreement between the share entry and direct path. Inventory file placement ranges count observations from eligible bounded scans. Overlapping mounts can cover the same files. Planner reports aggregate counts from the preview it displayed. Check the current Mover and revalidation indicators before relying on an earlier capture.

## Privacy and format

The diagnostics route and the download each construct their own allowlisted JSON. Resource records, dependency paths, names, stable identifiers and hashes, IP and MAC addresses, credentials, private paths and URLs, full browser user agents, exact timestamps, command output, raw logs, and configuration contents are excluded. Use **Download sanitized JSON** when sharing a support file.

**Detailed PDF** can include local names, paths, exact timestamps, and recorded evidence. **Share-safe PDF** replaces component identities with report-local aliases and uses allowlisted statuses, collector categories, and relative observation ages. It retains dependency structure, counts, and simulation outcomes. PDF generation runs in the browser.

Host refresh history stays in the plugin's private boot-local runtime directory. Browser observations stay in memory for the current page. The bundle has no host identifier or persistent browser identifier. Inventory counts and version numbers describe the environment and are included to support troubleshooting.

The versioned contracts are the [diagnostics API response](../../schemas/diagnostics.schema.json) and [downloadable support bundle](../../schemas/support-bundle.schema.json). Format 2.0 retains the earlier summary fields and adds the detailed sections. An older 1.0 server response can still contribute its summary to a format 2.0 download.
