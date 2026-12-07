# Test and verification strategy

This is the test plan for full product; the starter currently runs core Go unit tests and API tests. Live Unraid verification remains pending.

## Automated test pyramid

**Unit:** schema validation, ID stability, graph sorting, evidence propagation, reverse traversal, cycles, path certainty, risk band, scenario validation, serializer, secrets redaction, diff classification, recovery status semantics.

**Contract:** OpenAPI response shapes, valid/invalid requests, rate limits and body size, GraphQL adapter schema negotiation, collector IPC auth.

**Integration:** Docker inspect sanitized capture, Unraid XML parsing, libvirt domain XML, Btrfs/ZFS read-only metadata, SQLite migrations, snapshots and partial failures, UI network requests through authorized adapter.

**End to end:** ephemeral Unraid test machine (or disposable lab) containing at least 15 containers, 2 custom networks, 2 storage pools, 1 VM, a reverse proxy, a DB, VPN-routed container, and sample backup catalog. Test plugin install/restart/uninstall, auth and version compatibility.

## Priority matrix

| Scenario | Expected | Layer |
|---|---|---|
| Pool failure with 10 mounts + VM | Exact observed direct users and explicit transitive callers; backup unknown | Analyzer/E2E |
| Shared Docker network | No application-to-application dependency fabricated | Unit/E2E |
| Multinetwork 7.4 container | Every attachment captured; template-vs-live distinguished | Integration |
| `/mnt/user` shared path | Cannot claim unique physical pool without proof | Unit/E2E |
| Missing Docker daemon | Coverage unavailable/stale; previous snapshot retained | Integration |
| Docker inspect with secrets | No secrets stored/logged/returned | Unit/security |
| Two alternate paths, one inferred | Observed path wins | Unit |
| Circular service dependencies | Analyzer terminates; recovery order requires manual resolution | Unit |
| Pool renamed or device replaced | Stable ID strategy avoids misleading duplicates | Integration |
| Container update | Source of explicit call and expected restart mechanism surfaced | Unit/E2E |
| Port reuse on distinct IPs | Not a false conflict | Unit |
| VM disk on cache pool | Disk source resolved, no guest access | Integration |
| Previous snapshot corrupt | Last-good database remains recoverable | Integration |
| Background worker timeout | Bounded process, coherent partial status | Integration |
| Backup file exists but no drill | `backup_present_unverified` | Unit |
| Browser query `"><svg ...>` | Literal text; CSP and no XSS | Browser/security |
| Public `--listen 0.0.0.0` | Reject | Unit |
| Unauthenticated production session | 401/403 with no graph leak | Security/E2E |

## Golden fixture design

- `fixtures/homelab.json`: illustrative sample, not actual host state. It has 24 nodes and 39 edges.
- Future `fixtures/cases/`: explicit expected JSON outcome per scenario including `graph.json`, `impact.json`, `readiness.json`.
- Anonymized real Unraid captures are **local test artifacts only**, never committed without redaction and permission review.
- Produce per-version sample `Unraid 7.2`, `7.3`, `7.4 RC`, and future `8` when available. Each records OS build + API schema hash + expected commands/outputs.

## Local baseline verification

```bash
go test ./...
go vet ./...
go test -race ./...
go run ./cmd/impactguard validate -fixture fixtures/homelab.json
go run ./cmd/impactguard analyze -node pool:cache_apps -scenario failure
```

UI manual smoke test: run `make demo`, open same-machine localhost, test search and selection, observe risk labels, click graph nodes, expand evidence and warnings, test keyboard navigation, inspect browser console/network for unexpected external traffic.

## Nonfunctional / stress (target gates, not achieved)

- 500 nodes / 2,000 edges: p95 impact generation under 2 s on defined reference hardware.
- 2,000 nodes / 10,000 edges: bounded memory and UI stays responsive by collapsing graph neighborhoods.
- 100 malformed graph inputs: no panic; errors do not leak system secrets.
- 100 repeated failed collector attempts: backoff, no process storm.
- SQLite 100+ MiB retention: transactions atomic, space bounded.
- 24-hour lab soak: no significant memory leak and no unexpected writes to Unraid boot flash.
- Accessibility pass on Chrome/Firefox/Safari supported targets.
- Unraid install/upgrade/uninstall/boot persistence + rollback pass on each supported version.

## Test evidence expectations

For every release, commit: exact test command outputs, version matrix, known limitations, resource measurements, source code commit, release checksums, fixed security findings, and a dry-run installation plan. **Do not say "tested on Unraid" unless an actual Unraid system was used.**
