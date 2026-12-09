# ImpactGuard

ImpactGuard shows which Unraid containers, VMs, paths, shares, networks, and services could be affected by maintenance or a failure. The Dependency Map shows what each component uses, what depends on it, and the evidence behind each relationship. Scenario risk is a heuristic based on the evidence and recorded criticality.

## Install the dev preview

1. In the Unraid WebGUI, open **Plugins → Install Plugin** and paste the dev manifest URL. For an existing dev preview, use **Plugins → Check for Updates**. [ImpactGuard dev manifest](https://raw.githubusercontent.com/alexphillips-dev/ImpactGuard/dev/impactguard.plg)
2. Open **ImpactGuard** in Unraid’s main navigation. ImpactGuard captures inventory once when the page loads.
3. Select a component and run a scenario. Choose an affected component to trace its path and inspect the evidence. Use **List** for the same relationship controls on a smaller screen.
4. Open **Planner**, choose a component, and preview a change. Add ordered steps for maintenance, select a step to inspect its diagram and preflight checks, or compare two plans on the same capture. Select a marked component or connection to see the dependency path and the evidence behind its result.
5. Open **Diagnostics** to preview or download a sanitized support bundle. [Diagnostics guide](docs/testing/DIAGNOSTICS.md)

The dev installer targets x86-64 Unraid 7.2.9+, 7.3.x, and 7.4.x within those release families. The initial preview is qualified against versioned source and an isolated Unraid 7.4.1 userland. Validate collection and removal on the intended host before relying on it during maintenance. Unraid 8 integration is deferred. See [the dev package notes](docs/integrations/UNRAID_DEV_PACKAGE.md) for the exact test boundary.

The public dev preview verifies the archive SHA-256. For independent release verification, use a signed build and enroll the maintainer's key through an independent channel. [Signed installation and upgrade](docs/integrations/UNRAID_DEV_PACKAGE.md#signed-install-and-update)

## What the preview covers

- Capture live and stopped Docker containers, recorded mounts and network assignments, VM definitions, and Unraid storage inventory. Collection runs locally when the page opens and on demand through **Refresh**. Last-known observations survive an incomplete source refresh and are marked stale.
- Compare locally saved Unraid Docker templates with installed path, port, and network settings. Trace the Docker engine to its active storage and inspect its saved storage setting.
- Trace direct and indirect impact for failure, removal, update, migration, path changes, and network changes. The map shows all captured dependents and prerequisites of the selected component. Open a link to see its confidence, source, and observation time, or browse the grouped system overview.
- **Planner** previews ordered container, pool and disk changes on a pinned capture. Inspect the result after each step, including restart blockers and whether a later step assumes recovery. Evaluate a second member failure during a simulated replacement to see whether the observed pool layout can tolerate it. After an inventory refresh, select **Use latest snapshot** to evaluate the plan against the newer evidence.
- Inspect a share's primary storage, secondary storage, and Mover policy. Regular user-share paths can show multiple possible backing locations when Unraid lists them and each candidate passes an exact-path check. Recognized external mounts, verified managed aliases, and the existing parent of a missing path appear in Evidence.
- For pool-outage previews, Planner can show verified file impact on ordinary user-share paths. Select a marked path or relationship to see which checked files lose access, which have backing elsewhere, and which entries still need verification. The native **Recheck file placement** action prioritizes the selected path during a bounded metadata refresh. The refreshed capture is offered for review before the plan uses it. Application health remains a separate question.
- **Download PDF** creates a print-ready report from the active Dependency Map or Planner. It includes a snapshot summary, the current viewport or list, structured relationship and evidence sections, and the visible simulation and comparison when present. The report includes local component names and paths.
- Add [operator-defined application dependencies](docs/integrations/OPERATOR_DEPENDENCIES.md). Shared network membership alone creates separate container-to-network links.
- Review evidence-based preflight findings, export reports with identifiers redacted by default, and view a manual recovery checklist. Recovery becomes verified only with operator evidence of a successful drill for the same artifact and scope.
- Use **Compare snapshots** in the WebGUI to compare two captures saved during the current boot. For history across reboots, the local CLI supports an opt-in private history directory.
- A local event watcher coalesces Unraid lifecycle, Mover, workload, configuration, device, network, and selected log signals. It refreshes affected inventory and keeps verified snapshots available between changes. Manual refresh shows progress and outcomes in ImpactGuard.
- The authenticated WebGUI exposes fixed analysis reads and a rate-limited inventory refresh. ImpactGuard performs analysis and records snapshots. It has no workload control operations and requires no separate network listener. [Native activity and health integration](docs/integrations/UNRAID_NATIVE_ACTIVITY.md)

Coverage varies with host state and permissions. The preview uses local read-only collectors. GraphQL capability discovery, production history tooling, and external backup integrations are tracked in the [implementation backlog](docs/IMPLEMENTATION_BACKLOG.md).

## Local development

With Go 1.23 or later:

```sh
go test ./...
go vet ./...
bash scripts/check.sh
bash scripts/smoke.sh
go run ./cmd/impactguard serve -fixture fixtures/homelab.json
```

Open `http://127.0.0.1:8787` to explore synthetic data. `go run ./cmd/impactguard collect-docker` uses the local development Docker context. Native Unraid collection pins the local socket and fixed read-only commands.

On Unraid, run the installed CLI from the terminal.

```sh
ig=/usr/local/libexec/impactguard/impactguard
"$ig" history list
"$ig" history diff -before BASE_ID -after COMPARISON_ID
"$ig" history init -dir /private/local/history
"$ig" history save -dir /private/local/history -fixture /run/impactguard/snapshot.json
"$ig" recovery -fixture /run/impactguard/snapshot.json -node COMPONENT_ID -scenario failure
```

Persistent history needs a dedicated private directory on a filesystem that supports atomic no-replace rename. Initialization accepts an empty directory or one containing only integrity-verified ImpactGuard snapshots. Existing captures remain readable with `history list -dir PATH`. Substitute snapshot and component IDs from the inventory. The recovery command can also read an operator-maintained catalog via `-catalog`. Run it without a catalog first to get the current `scope_id`. See [recovery evidence](docs/phases/PHASE_4_RECOVERY.md) for the catalog contract.

Source and releases are distributed under the [MIT License](LICENSE).
