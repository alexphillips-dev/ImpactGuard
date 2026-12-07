# ImpactGuard document index

Use this sequence for effective Codex onboarding:

| Document | Purpose | Who reads it |
|---|---|---|
| `../README.md` | Existing runnable functionality and local commands | Everyone |
| `../AGENTS.md` | Mandatory Codex rules, safety and definition of done | Codex, reviewers |
| `START_HERE_CODEX.md` | Initial copy-paste prompt and working approach | Codex owner |
| `IMPLEMENTATION_BACKLOG.md` | IG-001 to IG-021 ordered tasks and acceptance | Tech lead / Codex |
| `product/PRODUCT_REQUIREMENTS.md` | PRD, jobs, KPIs, product safety | Product/design |
| `product/UX_SPEC.md` | Navigation, design tokens, accessibility, wireframe | Frontend |
| `product/ROADMAP_AND_RELEASES.md` | Shipping milestones and release criteria | Product |
| `architecture/ARCHITECTURE.md` | System model, process/data flow, host adapters | Backend |
| `architecture/DATA_MODEL.md` | Node/edge semantics, risk, coverage | Backend/data |
| `architecture/DEPENDENCY_RULES.md` | Correct evidence inference vs false positives | Backend/QA |
| `architecture/API_CONTRACT.md` | Implemented endpoints and planned API | Backend/frontend |
| `phases/PHASE_1_DISCOVERY.md` | Docker/storage/VM collection | Backend |
| `phases/PHASE_2_PREFLIGHT.md` | Scenario engine, preflight checks | Backend/frontend |
| `phases/PHASE_3_HISTORY.md` | Durable snapshots, semantic change correlation | Backend/data |
| `phases/PHASE_4_RECOVERY.md` | Backup readiness and operator plans | Backend/product |
| `security/THREAT_MODEL.md` | Root/socket risks, auth, privacy and release blockers | Security/tech lead |
| `security/PRIVACY_CHECKLIST.md` | Data collection/export review | Security |
| `testing/TEST_PLAN.md` | Fixture matrix, E2E acceptance, performance | QA |
| `integrations/UNRAID_COMPATIBILITY.md` | Verified public sources, version-specific unknowns | Unraid integration |
| `examples/SCENARIOS.md` | Worked examples and commands | Everyone |
| `examples/results/` | Exact generated impact JSON outputs | Backend/QA |
| `examples/templates/` | Backup manifest, dependency attestations, recovery checklist | Product/backend |
| `decisions/` | Architecture decision records | Reviewers |

- **Source code shortcuts** include `cmd/impactguard/`, `internal/model/`, `internal/analysis/`, `internal/collector/`, and `internal/server/`.
- **Contract shortcuts** include `schemas/graph.schema.json` and `schemas/openapi.yaml`.
**Test shortcuts:** `fixtures/`, `internal/*/*_test.go`, `scripts/check.sh` and `.github/workflows/ci.yml`.
