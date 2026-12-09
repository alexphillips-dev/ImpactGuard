# Native activity and health integration

ImpactGuard opens the saved inventory while its initial read-only capture runs. A local watcher coalesces native change signals and requests a new inventory generation. Watcher and manual captures use the same supervised worker, a 30-second deadline, and a shared exclusive lock. An interrupted attempt leaves the last committed snapshot readable. A newly accepted capture invalidates cached Diagnostics. Existing Planner sessions retain their selected capture until the operator chooses **Use latest snapshot**.

An incomplete automatic capture keeps unverified source work queued for bounded retries. Storage revalidation completes when the published observation matches the current mount generation. An incomplete Shares listing keeps its own retry queued while verified direct paths remain usable. Intentionally disabled services are treated as expected coverage limits.

## Sources and evidence

- Unraid’s mount, unmount and Docker start hooks flag a source change. The hooks return quickly and collection runs in the separate worker.
- Mover activity marks file placement as needing revalidation. After Mover finishes, ImpactGuard rechecks configured storage paths and reuses eligible Docker and VM observations. Unraid 7.4.1 can also expose progress when tracking is enabled. [Versioned Mover source](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/sbin/mover)
- Docker and libvirt events can select specific workloads for inspection. Libvirt lifecycle and device-add or device-remove events include both saved definition updates and live-only changes. An incomplete event stream, incompatible identities, or cached data outside the reuse window requires a complete inspection of that source. Changed workload paths are rechecked against storage.
- Configuration watches, Linux device and networking events, and a bounded set of log signals identify sources to refresh. A new relationship still requires an observation from the collector that owns it.
- Btrfs topology, allocation profiles, and device counters come from read-only kernel queries against the selected pool's pinned mount. Capture skips topology when that mount cannot be verified. ZFS status uses the installed device and has no command search path for module autoload. Planner can evaluate a single member failure when the captured layout and health support it. Cached Unraid SMART observations carry their own timestamps. [Linux Btrfs interface](https://github.com/torvalds/linux/blob/v6.18/include/uapi/linux/btrfs.h) · [Unraid cache pools](https://docs.unraid.net/unraid-os/using-unraid-to/manage-storage/cache-pools/)
- A mount ID check binds direct paths, symlink targets, and Unraid share-location attributes to the collector's observed mount. Planner, impact analysis, status, and Diagnostics also require a current watcher heartbeat and a matching host mount generation for the opened snapshot. During a remount, watcher restart, or publication in progress, storage coverage can temporarily require revalidation. A later stable capture restores verified evidence.
- Optional [Unraid GraphQL](UNRAID_GRAPHQL.md) queries attach observed status to inventory already identified by the local collectors.

## Native presentation

On every supported Unraid version, the authenticated page uses direct inventory capture for both automatic and manual refresh. The page shows progress, history-save warnings, or rate-limit outcomes in ImpactGuard. A fixed Nchan hint on ImpactGuard's own channel can announce that a capture is ready. Polling the authenticated activity endpoint provides a fallback. The ImpactGuard dashboard tile reads counts and source coverage from the existing authenticated status endpoint.

The storage banner reports live Mover activity or a watcher refresh that is actively rechecking storage. It clears after that work ends or activity polling becomes unavailable. Planner and Diagnostics continue to show unconfirmed evidence until their validation succeeds.

Native alerts are opt-in. Create `/boot/config/plugins/impactguard/notifications.cfg` containing only `enabled=yes` to enable native Unraid notifications. Alerts distinguish a confirmed missing path from a mount that could not be verified. An incomplete capture can leave the last verified comparison available for the next complete observation while the watcher runs. Alerts use fixed summaries and omit workload names, device identifiers, and paths. Remove that setting to disable alerts again.

The activity feed contains fixed source categories and snapshot metadata. Raw log lines, device identifiers, and GraphQL credentials remain outside support exports. Full installation and behavior on a running host still require a live Unraid check.
