# ImpactGuard

ImpactGuard shows which Unraid containers, VMs, paths, shares, networks, and services could be affected by maintenance or a failure. The Impact Explorer shows the dependency path and evidence for each result. Its risk score is a heuristic based on the selected scenario, evidence, and recorded criticality.

## Install the dev preview

1. Open **Plugins → Install Plugin** in the Unraid WebGUI.
2. Paste `https://raw.githubusercontent.com/alexphillips-dev/ImpactGuard/dev/impactguard.plg`, then select **Install**.
3. Open **ImpactGuard** in Unraid’s main navigation. ImpactGuard captures inventory once when the page loads.
4. Select a component and scenario, then review collection coverage, impact paths, and preflight findings.
5. Open **Diagnostics** to preview or download a sanitized support bundle. [Diagnostics guide](docs/testing/DIAGNOSTICS.md)

The dev installer targets x86-64 Unraid 7.2.9+, 7.3.x, and 7.4.x within those release families. The initial preview is qualified against versioned source and an isolated Unraid 7.4.1 userland. Validate collection and removal on the intended host before relying on it during maintenance. Unraid 8 integration is deferred. See [the dev package notes](docs/integrations/UNRAID_DEV_PACKAGE.md) for the exact test boundary.

## What the preview covers

- Capture live and stopped Docker containers, recorded mounts and network assignments, VM definitions, and Unraid storage inventory. Collection runs locally when the page opens and on demand through **Refresh**. Last-known observations survive an incomplete source refresh and are marked stale.
- Trace direct and indirect impact for failure, removal, update, migration, path changes, and network changes. Shared network membership creates separate container-to-network links. User shares keep their separate identity. ImpactGuard can verify exclusive share backing from the live link and mount records, and show possible backing for a regular share entry when Unraid reports one location and the direct path matches.
- Review evidence-based preflight findings, export reports with identifiers redacted by default, and view a manual recovery checklist. Recovery becomes verified only with operator evidence of a successful drill for the same artifact and scope.
- Inspect bounded snapshot history and semantic diffs from the local CLI. The WebGUI stores recent snapshots for the current boot. Saving snapshots across reboots is opt-in through a local history directory.
- The authenticated WebGUI exposes fixed analysis reads and a rate-limited inventory refresh. ImpactGuard performs analysis and records snapshots. It has no workload control operations and requires no separate network listener.

Coverage varies with host state and permissions. The preview uses local read-only collectors. GraphQL capability discovery, Unraid Docker template reconciliation, production history tooling, and external backup integrations are tracked in the [implementation backlog](docs/IMPLEMENTATION_BACKLOG.md).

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
"$ig" history save -dir /private/local/history -fixture /run/impactguard/snapshot.json
"$ig" recovery -fixture /run/impactguard/snapshot.json -node COMPONENT_ID -scenario failure
```

Use a private directory on the storage you choose for persistent history. Substitute snapshot and component IDs from the inventory. The recovery command can also read an operator-maintained catalog via `-catalog`. Run it without a catalog first to get the current `scope_id`. See [recovery evidence](docs/phases/PHASE_4_RECOVERY.md) for the catalog contract.

Source and releases are distributed under the [MIT License](LICENSE).
