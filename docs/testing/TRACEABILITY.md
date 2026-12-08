# Implementation and verification traceability

This record links implementation to the ordered backlog. Fixture and isolated
lifecycle checks document software behavior. Live Unraid results require a
named version and recorded host evidence.

| Issue | Implementation evidence | Verification |
| --- | --- | --- |
| IG-001 | Graph v1.0 schema, bounded decoder, stable identity helper and confidence-preserving canonicalization in `internal/graph` and `internal/model` | Decoder, model and existing impact tests, four graph fixtures, generated 1,200-node cycle and draft 2020-12 schema check |
| IG-002–003 | Versioned API, snapshot hash, privacy-safe errors, and explorer | OpenAPI/native pipe probes and Chromium tests for empty results, stale selections, keyboard, hostile markup, three viewport sizes, and JavaScript-disabled fallback |
| IG-004–006 | Filtered Docker inventory, allowlisted libvirt metadata and typed discovery outcomes, Unraid storage plus bounded kernel mount parsing | Collector tests cover stopped Docker, long records and records with deleted or namespace-relative filesystem roots, Unraid's `/mnt` self-bind and hidden child mounts, exclusive share aliases, inferred single-location regular share paths, ambiguous locations, unresolved direct-path reasons, encrypted XFS array-slot matching, and disabled, empty, unreachable and timed-out VM discovery. The `/mnt` bind was confirmed in the stock 7.4.1 startup script, and the stock SHFS daemon requires a 4 KiB buffer even for a short `system.LOCATIONS` value. The VM Manager setting and File Manager's location lookup were checked in WebGUI sources for Unraid 7.2.9, 7.3.6 and 7.4.1. Current location attribution on the affected live host remains pending. |
| IG-008 | One capture per native page load, manual refresh, bounded capture, private atomic snapshots, and stale last-good data | Chromium checks startup, manual capture, rate-limit fallback and standalone reads. Native tests cover concurrent collectors, last-good retention, runtime mode/symlink controls and refresh rate limits. |
| IG-009–013 | Scenario mechanisms, typed findings, scoped coverage and uncertainty, and redacted exports | Analysis and Chromium regressions for unrelated and cross-source coverage gaps, grouped findings, missing versus unresolved paths, port overlap, and opt-in details |
| IG-014–015 | Boot-local atomic history, optional directory, and semantic diff | Snapshot integrity, retention, concurrency, restart and conservative diff tests |
| IG-017–018 | Manual recovery plan and exact-artifact checks with an operator catalog | Scope and digest mismatch, stale inventory and dependency-cycle regressions. A real restore drill remains pending. |
| IG-019–020 | Native dev adapter, main navigation tab, installer and privilege split | WebGUI task registration verified in Unraid 7.2.9, 7.3.6 and 7.4.1. The package guard checks the matching launch route, and Chromium exercises Impact Explorer and Diagnostics at `/ImpactGuard`. Isolated official Unraid 7.4.1 package lifecycle and PHP session/CSRF checks supplement those tests. Live host qualification remains pending. |
| IG-022 | Sanitized native diagnostic API, bounded capture journal, Diagnostics tab, and versioned JSON export | Hostile-input and degraded-inventory tests, native worker and history-mode tests, Chromium checks for reloading the Diagnostics summary after a capture and sanitized download/fallback, and closed schemas for aggregate unresolved storage reasons and the possible-backing count |

GraphQL capability negotiation (IG-007), incident correlation (IG-016), and the future Unraid 8 adapter (IG-021) are outside this preview.
