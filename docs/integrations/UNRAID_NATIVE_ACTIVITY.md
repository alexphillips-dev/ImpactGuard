# Native activity and health integration

ImpactGuard opens the saved inventory while its initial read-only capture runs. A local watcher coalesces native change signals and requests a new inventory generation. Watcher and manual captures use the same supervised worker, a 30-second deadline, and a shared exclusive lock. An interrupted attempt leaves the last committed snapshot readable. A newly accepted capture invalidates cached Diagnostics. Existing Planner sessions retain their selected capture until the operator chooses **Use latest snapshot**.

## Sources and evidence

- Unraid’s mount, unmount and Docker start hooks flag a source change. The hooks return quickly and collection runs in the separate worker.
- Mover activity marks file placement as needing revalidation. After Mover finishes, ImpactGuard rechecks configured storage paths and reuses eligible Docker and VM observations. Unraid 7.4.1 can also expose progress when tracking is enabled. [Versioned Mover source](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/sbin/mover)
- Docker and libvirt events can select specific workloads for inspection. An incomplete event stream, incompatible identities, or cached data outside the reuse window requires a complete inspection of that source. Changed workload paths are rechecked against storage.
- Configuration watches, Linux device and networking events, and a bounded set of log signals identify sources to refresh. A new relationship still requires an observation from the collector that owns it.
- Pool topology reads follow the native ZFS and Btrfs interfaces. Planner can evaluate a single member failure when the captured layout and health support it. Cached Unraid SMART observations carry their own timestamps. See [Unraid cache pools](https://docs.unraid.net/unraid-os/using-unraid-to/manage-storage/cache-pools/).
- Optional [Unraid GraphQL](UNRAID_GRAPHQL.md) queries attach observed status to inventory already identified by the local collectors.

## Native presentation

Compatible Unraid 7.4 WebGUI builds expose manual refresh jobs in the native task tray. The authenticated page can recover the capture's history-save warning or rate-limit outcome when the task finishes. Older supported versions use the authenticated synchronous refresh. Nchan can announce that a capture is ready, while polling the authenticated activity endpoint provides a fallback. The ImpactGuard dashboard tile reads counts and source coverage from the existing authenticated status endpoint.

Native alerts are opt-in. Create `/boot/config/plugins/impactguard/notifications.cfg` containing only `enabled=yes` to enable native Unraid notifications for new verified warnings. Alerts use fixed summaries and carry no workload names, device identifiers, or paths. Remove that setting to disable alerts again.

The activity feed contains fixed source categories and snapshot metadata. Raw log lines, device identifiers, and GraphQL credentials remain outside support exports. Full installation and behavior on a running host still require a live Unraid check.
