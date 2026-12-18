# API v1 contract

The standalone listener binds to loopback and serves read-only requests against one captured graph. The native Unraid PHP adapter uses the same analyzer through fixed `/plugins/impactguard/api.php?route=...` reads. It requires a verified WebGUI session and passes the snapshot to an unprivileged worker. The canonical read contract is [the OpenAPI document](../../schemas/openapi.yaml).

| Route | Response |
|---|---|
| `GET /api/v1/health` | `status`, `mode`, `read_only`, and `origin` |
| `GET /api/v1/status` | Snapshot identity, capture time and age, freshness, origin, schema version, source coverage, node and edge counts, and warnings when present |
| `GET /api/v1/graph` | The full [normalized graph](../../schemas/graph.schema.json) |
| `GET /api/v1/diagnostics` | Allowlisted [diagnostic summary](../../schemas/diagnostics.schema.json) with aggregate inventory, capture health, and recent operational outcomes |
| `GET /api/v1/components?kind=container&offset=0&limit=50` | `snapshot_id`, `items`, `offset`, `limit`, and matching `total` |
| `GET /api/v1/impact?node=pool%3Acache_apps&scenario=failure` | Snapshot metadata, scenario mechanics, paths and evidence, typed preflight findings, coverage, and a manual recovery checklist |
| `GET /api/v1/planner?node=pool%3Acache_apps&action=offline_pool&snapshot=…` | Snapshot metadata, the simulated action, a scenario report, states keyed to captured components and relationships, and available pool file-placement evidence |

The graph, status, components, impact and Planner responses share `X-ImpactGuard-Snapshot-ID`. Status, components, impact and Planner also carry the ID as `snapshot_id` in JSON. The ID is the lowercase SHA-256 digest of the canonical graph JSON. The graph response uses those same canonical bytes and fits the 10 MiB import limit. The ID identifies a specific capture and changes when normalized content or capture time changes. The standalone process keeps its capture for the lifetime of its handler.

Status and impact include the UTC `collected_at` and nonnegative `age_seconds`. `capture_freshness` describes the age of the capture and changes from `fresh` to `stale` at 15 minutes. Status, impact, Planner, and Diagnostics assess source age at query time. A recent capture can report `freshness: stale` when a source observation expires, even when the stored coverage row was current at capture. A future source timestamp results in `freshness: unknown`. The bundled demo reports `demo`. A future capture timestamp or an empty graph with all coverage unavailable has `age_seconds: null` and reports `unknown` for live input. Coverage preserves the last observation time and the latest attempt's fixed `reason` code when present. Current preflight, Planner, and recovery conclusions require a current capture and the relevant source observations. Optional `unraid-api` enrichment remains visible in overall status and does not block conclusions based on other sources.

Components are ordered by ID and filtered by exact, case-sensitive `kind` when supplied. Omit `kind` or pass an empty value to list all kinds. `offset` defaults to 0 and accepts integers through 2,147,483,647. `limit` defaults to 50 and accepts 1 through 200. An unknown kind or an offset past the last result returns an empty `items` array. The reported `total` is the count after filtering, before paging.

Impact requires an existing `node` ID. An omitted or empty `scenario` uses `failure`. A successful response includes `impacts: []` when the graph has zero matching dependencies. Each impact's `hops` identifies the exact directed relationships in the visible portion of its path by endpoints, relation and confidence. An abbreviated path retains the selected prerequisite as its last item and omits the edge that would cross the abbreviation. The full source inventory remains in `coverage`. `coverage_limits` lists source gaps relevant to the selected component and scenario. `coverage_state` is `complete`, `partial` or `unknown` and also accounts for unverified dependencies in the selected scope. Zero matches with material coverage gaps can produce an unknown risk assessment.

Diagnostics returns a sanitized summary even when the snapshot is unavailable or rejected. The native read is `GET /plugins/impactguard/api.php?route=diagnostics` and requires the standard WebGUI session. For the on-screen Diagnostics tab, `workspace=1` returns the same summary under `support` with optional local coverage, capture time, and age from the same opened snapshot. Both forms omit the stable snapshot identity. The downloadable [support bundle](../testing/DIAGNOSTICS.md) uses only the sanitized summary and separate browser observations composed locally.

If the native Diagnostics worker fails, the parent discards partial output and returns HTTP 503 with a fixed `error` and an allowlisted [worker code](../testing/DIAGNOSTICS.md#analysis-worker-failures) in `code`. Both native forms support this fallback. Failures upstream of that worker can still return a generic 503 without a code. The browser keeps `server` null in either case.

## Planner simulation

Planner requires the active capture's `snapshot` digest. A quick preview also takes the selected `node` and one applicable `action` (`stop_container`, `remove_container`, `offline_pool`, `fail_disk`, or `remove_disk`). An ordered preview instead takes `steps`, a compact JSON array of up to eight `{"node":"…","action":"…"}` entries, and the zero-based `step` to display. Ordered plans also support `start_container`, `restore_pool`, `replace_disk`, and `finish_rebuild`. The authenticated WebGUI uses `GET /plugins/impactguard/api.php?route=planner` with the same parameters. A digest mismatch returns `409 snapshot_changed` before analysis and identifies the current capture in the response header. Load the latest capture explicitly before retrying.

The `report` describes the simulated scenario and its coverage. `components` identifies affected dependents by captured ID with state `affected`, `uncertain`, or `partial`. An ordered preview also marks explicit outages as `unavailable`. `relationships` identifies captured edges by their endpoints, relation and confidence and adds a simulation state of `broken`, `affected`, `uncertain`, or `partial`. For a pool outage, `partial` identifies an impact supported by verified files within a user-share path. The path can still include files on other storage or files beyond the verification scope. `storage_outcome_unknown` marks cases where a disk scenario cannot establish the broader storage outcome.

An ordered response includes `timeline` summaries for each step and the selected zero-based `step`. The detailed overlay represents cumulative simulated changes through that step. Each step records whether the action applies, is blocked, or depends on conditions. Blocker `provenance` describes whether it is established by the `plan`, supported by `capture` evidence, or `uncertain`. Both comparison plans use the same snapshot digest. The simulation keeps its state in the request and performs no host actions. Replacement forecasts use current supported filesystem topology and treat the replacement as unavailable until the simulated rebuild finishes. A completed rebuild is a scenario assumption.

`fail_disk` models abrupt loss of the selected disk. On a pool member, `remove_disk` models logical filesystem membership removal, which can change allocation and redundancy. Both preview routes withhold a pool availability forecast for that removal. Subsequent ordered steps on the same pool account for that uncertainty. A restart can be conditional when a prerequisite is uncertain. Current evidence of a missing required path or Docker network, an unavailable namespace provider, or a required host port already published at that step can block a restart. Port occupancy reflects earlier simulated stops, removals, and starts. A blocker established by plan order survives storage evidence expiry.

Per-component `explanations` identify the cause and relevant graph hops where available. Positive evidence that checked files retain backing can be returned in `keeps_access`. Application availability depends on the service and its full set of prerequisites.

For pool loss forecasts, optional `storage_verification` records available file-placement counts on affected paths. `path_id` refers to a captured node, and `observed_at` timestamps the metadata check. `files_on_pool` counts checked files with a single verified backing on simulated unavailable storage. Ordered plans count each unavailable pool once. `files_elsewhere` counts checked files with a single verified backing on another volume. `multiple_locations` counts checked entries reported at more than one location. This count leaves content equivalence unknown. `unverified` counts inspected entries whose placement could not be established. `complete` records completion of the bounded path check, with an interrupted or exhausted check reporting false. The totals describe inspected entries only. A `partial` overlay can identify a directly observed storage consumer of those files while its application availability remains uncertain. Planner and Diagnostics require an unambiguous current source observation and a matching candidate relationship for every pool named by the recorded counts.

Native Planner and status responses set `storage_changing` when ImpactGuard cannot confirm the capture's current storage generation, including during Mover activity or pending revalidation. Status, impact, Planner, and Diagnostics then mark the recorded storage coverage stale. Planner omits file-placement verification and native topology forecasts, and shows uncertain physical impact for pool and disk actions that depend on expired or unconfirmed storage observations. The captured graph and snapshot identity stay the same. `storage_assessment` reports a qualified pool member forecast or a currently emulated array slot when current, scoped evidence supports it.

On the authenticated native `activity` route, `pending_storage` indicates unconfirmed storage evidence and `storage_rechecking` reports an active watcher refresh with pending storage work. The workspace tracks evidence validity independently of the snapshot ID. Aging or storage revalidation can change the displayed assessment while the underlying graph and pinned plan steps stay the same.

The Unraid WebGUI also provides authenticated `GET ?route=activity` for fixed native change categories, Mover state, pending storage, and the latest capture ID. ImpactGuard publishes a fixed wake-up hint through the native Nchan socket and the browser reads current state through the authenticated routes. The gateway admits up to six concurrent read workers and one foreground refresh. A saturated worker group returns HTTP 429 with `Retry-After`.

Planner reads the evidence from the supplied capture. The authenticated native gateway also accepts CSRF-protected `POST ?route=planner-recheck&snapshot=…&node=…` for a captured ordinary virtual-share storage path. This prioritizes a bounded placement check through the existing native storage collector. A changed snapshot, ambiguous mount, or active Mover can prevent publication. A late mount change or Mover transition returns `409 storage_changing`, and another failure to publish proof returns `409 placement_unavailable`. A graph already published in that window remains available with unconfirmed storage evidence. The user explicitly accepts a newer capture before the plan uses it. Results too large for the native transport return `503 preview_unavailable`.

## Native snapshot comparison

| Authenticated WebGUI read | Response |
|---|---|
| `GET /plugins/impactguard/api.php?route=history` | `snapshots` ordered newest first and an `unavailable` count for unreadable entries. Each capture includes its ID, capture time, origin, counts, and coverage indicator. |
| `GET /plugins/impactguard/api.php?route=compare&base=…&target=…` | Semantic component and relationship changes, names and kinds for involved components, bounded before-and-after summaries when available, total change counts, a detail limit indicator, and counts of removals the evidence cannot establish. |

Comparison accepts two different lowercase SHA-256 snapshot IDs from the boot-local history. The worker checks file safety and capture integrity. Pool data-member changes require a positive observation and a complete, comparable census of the same pool in the other capture. VM disk and network observations from incompatible definition views are omitted from the comparison with a warning. An observed VM dependency removal can be verified with complete libvirt evidence and comparable definitions even when an unrelated collector is partial. Changes in runtime path resolution and backing verification are excluded from configuration changes. These authenticated responses include local topology labels. The sanitized support export records only operation categories and outcomes for these routes. Standalone mode has one fixture or captured graph. Use the local history CLI to compare files saved outside the boot-local store.

The History workspace uses these existing routes. Before-and-after component summaries may include explicitly supported settings. Relationship summaries may include the snapshot's endpoint labels, bounded observation source and time, and the access mode reported for Docker bind and volume mounts. These summaries use an allowlist of display fields.

Findings projects confirmed conditions from the current loaded graph and effective source coverage. Diagnostics records workspace activity using fixed categories.

## Error responses

Standalone API responses carry `X-ImpactGuard-API-Version: v1`, `X-Request-ID`, and `Cache-Control: no-store`. Core error responses include the request ID and a compatible `error` string. Native PHP errors such as unauthorized, malformed, or unavailable responses provide a short safe `error` message.

```json
{
  "error": "Choose a component to analyze.",
  "code": "missing_node",
  "message": "Choose a component to analyze.",
  "request_id": "a41d5d8ef18b451ca72e6319939f018b"
}
```

| HTTP status | Codes |
|---|---|
| 400 | `invalid_query`, `missing_node`, `invalid_selection`, `invalid_pagination` |
| 404 | `route_not_found` |
| 405 | `method_not_allowed` with `Allow: GET, HEAD` |
| 409 | `snapshot_changed` when a Planner request names a different capture |
| 503 | `snapshot_unavailable` when the handler receives an invalid graph, or `preview_unavailable` when the Planner result exceeds the response budget |

The encoded query is limited to 2,048 bytes for standard reads and 4,096 bytes for Planner previews. The decoded `node` limit is 256 UTF-8 bytes. `scenario` and `kind` allow up to 64 UTF-8 bytes. The API rejects unknown or repeated parameters, malformed encodings, invalid UTF-8, and control characters. Safe errors carry neither request input values nor internal validation details.

## Planned routes and changes

| Method | Route | Purpose | Phase |
|---|---|---|---|
| GET | `/api/v1/components/{id}/dependencies` | Direct and transitive prerequisites | 1 |
| GET | `/api/v1/impact?node=&scenario=&snapshot=` | Report for a selected historical snapshot | 2 |
| GET | `/api/v1/preflight?node=&scenario=` | Rules and blockers | 2 |
| GET | `/api/v1/exports/{report_id}` | Redacted report by ID | 2 |
| GET | `/api/v1/snapshots` | Timeline | 3 |
| GET | `/api/v1/snapshots/{id}/diff?other=` | Semantic diff | 3 |
| GET | `/api/v1/incidents/{id}/suspects` | Evidence-based correlation | 3 |
| GET | `/api/v1/readiness?node=` | Backup and restore evidence | 4 |
| GET | `/api/v1/plans/{id}` | Static reviewed recovery plan | 4 |

The handler reads captured graph data. It performs no host discovery, shell execution, or writes. Graph and report bodies can contain sensitive topology, so support use requires a separate redaction contract.

Native `POST /plugins/impactguard/api.php?route=refresh` is the WebGUI's local inventory capture operation. The authenticated page calls it once on load and again when the operator uses **Refresh**. Its only form input is the Unraid `csrf_token`. It returns `{"status":"ok"}` with an optional history-write warning, HTTP 429 for a busy or rate-limited capture, or a safe error. The former `refresh-task` POST remains a compatibility alias for older tabs and runs the same direct capture. Native task polling is retired. Catalog-based recovery assessment is available through the local CLI.

Downloads are generated in the browser. Potential impact JSON and Markdown are redacted by default and offer a separate option to include local details. Diagnostics support JSON always uses an anonymous aggregate projection. Dependency Map and Planner default to **Detailed PDF**, which can contain local names, paths, timestamps, and evidence. Select **Share-safe PDF** to replace identifying details with report-local aliases and allowlisted evidence categories.
