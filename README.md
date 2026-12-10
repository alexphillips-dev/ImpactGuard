![ImpactGuard banner showing a dependency map and the effect of a service failure](docs/assets/banner.png)

[![Stable release](https://img.shields.io/github/v/release/alexphillips-dev/ImpactGuard?label=Stable&style=flat-square)](https://github.com/alexphillips-dev/ImpactGuard/releases/latest)
[![Dev preview version](https://img.shields.io/badge/dynamic/xml?url=https%3A%2F%2Fraw.githubusercontent.com%2Falexphillips-dev%2FImpactGuard%2Fdev%2Fimpactguard.plg&query=%2FPLUGIN%2F%40version&label=Dev%20preview&color=b91c1c&style=flat-square)](https://github.com/alexphillips-dev/ImpactGuard/blob/dev/CHANGELOG.md)
[![Unraid 7.2.9 through 7.4.x](https://img.shields.io/badge/Unraid-7.2.9%E2%80%937.4.x-f15a2d?style=flat-square&logo=unraid&logoColor=white)](docs/integrations/UNRAID_COMPATIBILITY.md)
[![Dev build and tests](https://github.com/alexphillips-dev/ImpactGuard/actions/workflows/ci.yml/badge.svg?branch=dev&event=push)](https://github.com/alexphillips-dev/ImpactGuard/actions/workflows/ci.yml?query=branch%3Adev)
[![Read-only analysis](https://img.shields.io/badge/Analysis-Read--only-176455?style=flat-square)](SECURITY.md)
[![MIT license](https://img.shields.io/github/license/alexphillips-dev/ImpactGuard?style=flat-square)](LICENSE)

# ImpactGuard

ImpactGuard is a read-only Unraid plugin for tracing dependencies and previewing maintenance. See which Docker containers, VMs, networks, shares, pools, disks, and paths a change could affect, and inspect the evidence behind each result in the Unraid WebGUI.

## Install ImpactGuard

ImpactGuard supports x86-64 Unraid 7.2.9 and later stable releases in the 7.2, 7.3, and 7.4 series. Open **Plugins → Install Plugin** and paste the URL for the channel you want.

### Stable release · `main`

Recommended for regular use. [Stable installer](https://raw.githubusercontent.com/alexphillips-dev/ImpactGuard/main/impactguard.plg) · [Latest release notes](https://github.com/alexphillips-dev/ImpactGuard/releases/latest)

```text
https://raw.githubusercontent.com/alexphillips-dev/ImpactGuard/main/impactguard.plg
```

### Dev preview · `dev`

Use this channel to test changes before they reach stable. [Dev installer](https://raw.githubusercontent.com/alexphillips-dev/ImpactGuard/dev/impactguard.plg) · [Dev changelog](https://github.com/alexphillips-dev/ImpactGuard/blob/dev/CHANGELOG.md)

```text
https://raw.githubusercontent.com/alexphillips-dev/ImpactGuard/dev/impactguard.plg
```

### After installation

Open **ImpactGuard** in the top navigation to start your first inventory capture. Select a component to explore its dependencies or open **Planner** to simulate a change.

**Plugins → Check for Updates** follows the installed channel. To switch channels, install the target channel’s URL when its version is newer than the installed build. [Installation and channel switching](https://github.com/alexphillips-dev/ImpactGuard/wiki/Installation-and-Updates)

## What you can do

| Area | What it shows |
| --- | --- |
| **Dependency Map** | Explore prerequisites and dependents in a draggable diagram, a relationship list, or a system inventory. Filter by resource, relationship, and confidence, then inspect the source and age of the evidence. |
| **Maintenance Planner** | Simulate container stops or removals, pool outages, disk failures, and disk replacement with a rebuild. Preview ordered steps, review restart blockers, and compare two plans on the same snapshot. |
| **History** | Compare captures from this boot, inspect changes and coverage warnings, and open a current component in the Map or Planner. |
| **Findings** | Review confirmed missing workload paths and missing Docker network assignments grouped by affected resource. |
| **Storage evidence** | Inspect mount resolution, share policy, pool membership, and file placement. Recheck a selected user-share path when physical backing remains unclear. |
| **Reports and diagnostics** | Export the current view or full filtered map as a searchable PDF with clickable evidence. Planner PDFs include a maintenance brief and A/B outcomes when a comparison is open. Use share-safe PDF aliases or download sanitized diagnostics JSON for support. |

ImpactGuard refreshes affected inventory after relevant native events and identifies stale or incomplete evidence. Simulations never execute maintenance actions. Verified backing can establish where checked files reside. Application availability still depends on the workload and its prerequisites. [Evidence model](docs/architecture/DEPENDENCY_RULES.md)

## Screenshots

Screenshots will be added here.

<!-- Paste the screenshots into docs/assets/screenshots/ and uncomment the matching lines. -->
<!--
### Dependency Map
![Dependency Map diagram with a selected component and its evidence](docs/assets/screenshots/dependency-map.png)
-->
<!--
### Maintenance Planner
![Maintenance Planner showing a simulated disk failure and its effect](docs/assets/screenshots/maintenance-planner.png)
-->
<!--
### Diagnostics
![Diagnostics showing data coverage, system summary, and sanitized export](docs/assets/screenshots/diagnostics.png)
-->
<!--
### PDF report
![First page of an exported Maintenance Planner report](docs/assets/screenshots/pdf-report.png)
-->

## Support and development

Use the issue chooser to report a bug or request a feature. For troubleshooting, you can attach the sanitized JSON from **Diagnostics**. [Open an issue](https://github.com/alexphillips-dev/ImpactGuard/issues/new/choose) · [Diagnostics guide](docs/testing/DIAGNOSTICS.md)

Find workflows, troubleshooting steps, and worked examples in the [ImpactGuard wiki](https://github.com/alexphillips-dev/ImpactGuard/wiki).

To explore synthetic data locally, run `go run ./cmd/impactguard serve -fixture fixtures/homelab.json` and open `http://127.0.0.1:8787`. See [Contributing](CONTRIBUTING.md), the [documentation index](docs/DOCUMENT_INDEX.md), and the [changelog](CHANGELOG.md).
