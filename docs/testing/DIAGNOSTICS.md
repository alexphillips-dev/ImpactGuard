# Diagnostics and support bundles

Open **Diagnostics** in ImpactGuard to review the current capture and build a support bundle. Diagnostics reloads its summary after a capture or when you next open it. Preview the JSON and use **Download sanitized JSON**. The download stays in the browser until you share it. It still includes browser-side observations when the diagnostics endpoint cannot be reached.

## What the download contains

| Area | Support data |
| --- | --- |
| Environment | ImpactGuard and Unraid version markers when available, Go version, server operating system and architecture, coarse browser and display settings, and the stock Unraid theme when recognized |
| Inventory | Separate capture freshness and collection coverage, per-source outcomes and fixed reason codes when available, resource and relationship counts, storage resolution, possible-backing and unresolved-path reason counts, filesystem categories, Docker and VM states, network membership counts, and evidence quality |
| Discovery | Up to 24 admitted refresh attempts from this boot, newest first, with outcome and elapsed-time bands, per-collector outcomes and fixed reason codes when available, and whether a history copy was saved |
| History | Counts of eligible and unreadable snapshot files from their metadata, and storage availability. Per-file graph integrity is evaluated by the history workflow. |
| Browser | Up to 32 recent ImpactGuard operations from the current page, with fixed outcomes, HTTP status when available, and elapsed-time bands. Recent analysis includes scenario, risk and scenario coverage categories, impact counts, and known preflight rule and severity counts. |

Refreshes that reach the capture worker can leave an entry with no recorded completion. The browser-side operation list captures responses such as rejected or rate-limited actions when the page received them. ImpactGuard requests a capture once when its Unraid page loads. **Refresh** requests another capture. **Reload diagnostics** reads diagnostic state.

Use the `storage-path-resolution` reason to distinguish mount table access, read, size, parse and resolution outcomes. A direct path requires matching current Unraid inventory and kernel mount evidence. An exclusive `/mnt/user/<share>` path can be physically verified when its live symlink and mount records agree with a managed pool. A regular `/mnt/user` path can contribute to **with possible backing**, a subset of share-level paths. This count uses the location of the exact configured entry at capture time, cross-checked against the direct path and current disk or pool mount. It supports an inferred dependency. Descendants and existing workload mounts require their own checks. Multiple or unverified locations and `/mnt/user0` remain share-level. The [Unraid 7.4.1 File Manager](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/include/Browse.php#L158-L217) uses the `system.LOCATIONS` attribute for share entries.

The `libvirt` reason distinguishes an explicitly disabled VM Manager, connection or permission failures, timeouts, and successful enumeration with zero VMs. Some incomplete captures retain older observations. Their coverage rows mark the evidence as stale and can show a reason from the latest attempt.

Linux can report a deleted bind-mount root or a filesystem root relative to a namespace. ImpactGuard uses the separate mount point to limit which paths are affected. A record whose known mount point is outside `/mnt` and its ancestors is outside storage coverage. When ImpactGuard cannot establish a record's scope, physical path verification is unavailable. Unraid 7.4.1 binds `/mnt` to itself during startup. ImpactGuard checks that bind against the filesystem root and uses its mount ID to verify direct disk, pool and SHFS children. [Linux mountinfo fields](https://man7.org/linux/man-pages/man5/proc_pid_mountinfo.5.html) and [cgroup namespace behavior](https://man7.org/linux/man-pages/man7/cgroup_namespaces.7.html).

**Unresolved storage paths** counts the first failed check for each distinct unresolved path in the capture. The fixed categories distinguish paths outside managed storage, unverified disks or pools, mount evidence gaps, and filesystem metadata failures. Earlier captures with unresolved paths can report an unknown reason. The counts contain no path or device identifiers.

Select a share-level path in **Dependency Map** to see its backing outcome. Recent captures can include a fixed reason such as multiple reported locations, a missing location, an unverified share or backing mount, or a mismatch between the share entry and direct path. This path-level reason is visible in the authenticated map. The support bundle uses aggregate inventory counts and omits individual path records.

## Privacy and format

The diagnostics route and the download each construct their own allowlisted JSON. The bundle contains aggregate facts, known categories, and time and size bands. Resource records, dependency paths, arbitrary text, names, identifiers, IP and MAC addresses, credentials, private paths and URLs, full browser user agents, precise timestamps, and raw logs are outside the support format. Mount records, VM configuration values, and command output stay outside the bundle. Session credentials remain confined to the host's WebGUI authentication flow. The recovery and impact reports remain separate operator tools. Their redacted exports use timestamps only as age bands and exclude the snapshot digest.

Host refresh history stays in the plugin's private boot-local runtime directory. Browser observations stay in memory for the current page. The bundle has no host identifier or persistent browser identifier. Inventory counts and version numbers describe the environment and are included to support troubleshooting.

The versioned contracts are the [diagnostics API response](../../schemas/diagnostics.schema.json) and [downloadable support bundle](../../schemas/support-bundle.schema.json).
