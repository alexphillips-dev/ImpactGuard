# Dependency rules — explicit decision table

| Source observation | Edge(s) | Confidence | Notes |
|---|---|---|---|
| `docker inspect` mount bind source | container → storage_path | observed | Captures actual mount mapping, not physical pool |
| Verified pool owns mount source | storage_path → pool | observed | Requires authoritative pool + path backing proof |
| Docker networks list contains N | container → network N | observed | Attachment, NOT service call to another member |
| Unraid Docker template wants network N, live missing | container desired → network N | observed, desired-state only | Must not report as live attachment |
| Libvirt XML domain disk path P | VM → storage_path P | observed | Guest disk contents not inspected |
| Running persistent guest's saved disk or network differs from the live view | VM → saved path or network via `configured_for` | observed | Next-start configuration. Use it for maintenance checks without attributing a current outage. |
| Reverse proxy config explicitly targets service B | proxy route → service B | observed | Source reviewed and sanitized |
| App-specific endpoint is attested by operator | app → backend | observed if current attestation and provenance | Does not prove reachability |
| App might conventionally use a DB | app → DB | inferred | Explicit hypothesis and validation action |
| Same network or share membership | none between peers | n/a | Co-location is not dependency |
| Different apps reuse TCP 8080 internally | none | n/a | Not necessarily a port conflict |
| Unverified backup manifest | no availability edge | n/a | A readiness record, not runtime dependency |
| `/mnt/user/foo` mentions a pool name in folder | none to physical pool | n/a | Share location ambiguous without resolution |
| Stale collector shows old link | previously observed with stale flag | observed/stale | Cannot present it as fresh observed state |

## Proving service calls without secrets

Prefer explicit service declarations, sanitized application configs and operator attestations. Do not scrape passwords or embed full environment variable values. If an environment variable is required to identify a backend, compute a trusted non-sensitive endpoint extraction in a reviewed local collector, then discard the secret value before persistence. For first release, opt-in structured declarations may be simpler and safer.

## Failure propagation criteria

- Resource removal/failure: reverse dependency path can indicate potential impact if required component actually becomes unavailable.
- Update: annotate possible transient restart; configuration change may be non-disruptive.
- Network change: attachment is an affected consumer, but absent a known service call don't claim a peer-to-peer outage.
- Pool migration: model precondition checks and path identity changes; safe migration can avoid disruption.
- Backup status is a recovery modifier, not a runtime failure dependency.

**Implementation gap:** starter reverse BFS traverses all edges without scenario relation filtering and uses a basic score. Implement the full criteria in IG-009 with scenario tests.
