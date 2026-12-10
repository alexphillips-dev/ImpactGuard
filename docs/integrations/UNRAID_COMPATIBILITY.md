# Unraid compatibility and research notes

The stable and dev installers support x86-64 Unraid 7.2.9 and later stable releases in the 7.2, 7.3, and 7.4 series. Versioned WebGUI sources and isolated lifecycle results are recorded in the [package verification guide](UNRAID_DEV_PACKAGE.md). Live installation and browser acceptance are tracked separately. The research notes below preserve the original integration decisions.

**Checked:** 2026-11-04. These source references guide implementation; they do **not** mean the adapter or installer has been tested.

## What is publicly documented

1. **Unraid OS 7.2+**: Official Unraid API is built into OS with GraphQL. API keys, WebGUI session cookies and OIDC are documented; read-only access must be scoped to actual supported role/permission features. https://docs.unraid.net/API/ and https://docs.unraid.net/API/how-to-use-the-api/
2. **Documented GraphQL example**: Official API docs show `dockerContainers { id names state status autoStart }` and array status queries. They do not by themselves establish every field needed for mounts, storage pool ownership and VM XML; use exact target-version introspection. https://docs.unraid.net/API/how-to-use-the-api/
3. **Unraid OS 7.4.0-rc.2** (2026-10-22): Release notes describe multiple Docker custom networks, retained across container recreation/update, plus UI/OS changes. This is a **release candidate**, not evidence of stable 7.4 release status. https://docs.unraid.net/unraid-os/release-notes/7.4.0/
4. **Unraid 8** (official Q&A 2026-10-15): Fedora/uCore-based next version, native Docker Compose, revised plugin system with permission declarations, developer tooling **to come**, public beta targeted for early 2027. Do not invent new plugin SDK manifest or production readiness. https://unraid.net/blog/unraid-8-qa and https://unraid.net/blog/unraid-8-announced
5. **Unraid plugins:** Official documentation recommends plugins for direct OS/WebGUI integration, cautions about privileges and system risk. https://docs.unraid.net/unraid-os/using-unraid-to/customize-your-experience/plugins/
6. **Community Apps plugin entries:** Plugin URL plus support/project details required for submission; moderation is manual. https://ca.unraid.net/submit/help/repository-xml

## Original version support plan

| Version | Status on 2026-11-04 | Integration strategy | Confidence |
|---|---|---|---|
| Unraid 7.2.x | GraphQL built in | Official API when sufficient, read-only host adapters for gaps | API existence documented; live integration untested |
| Unraid 7.3.x | Existing 7.x family | Version-gated adapter, lab fixture tests | Untested |
| Unraid 7.4.0-rc.2 | Release candidate publicly documented | Capture multiple networks; verify template/runtime differences | Feature documented; live integration untested |
| Unraid 8 alpha/beta | Future target | New SDK and permissions when released | No install format assumed |

Do not assert support of exact point releases until they pass installation, auth, metadata, and upgrade tests.

## Real lab capture checklist

Record the OS version, GraphQL schema hash, API authentication method without credentials, filesystem types, Docker network layout, VM state, collector errors, and log modes in a sanitized sample. Include a 7.4 multinet template with one stopped and one running container. Exercise the shipped manifest and `.page` routes from `integrations/unraid7/` through the actual install, upgrade, and removal workflow on the target version.

## Future API change strategy

Capability negotiation first, version string second. Treat unavailable fields as a partial collector, not a fatal server failure. Keep unofficial Unraid internal files isolated behind adapters and tests. If Unraid 8 replaces plugin hooks, only replace integration layer and keep graph/history/recovery engines unchanged.

## Market overlap, to re-evaluate

Existing tools can cover configuration checks, backup/restore snapshots, dependency mapping and diagnostics individually; don't publish assertions of originality or competitive gaps without a fresh verification, license review and end-user interview process. Position ImpactGuard as a **workflow** differentiator, not an absolute first-to-market claim.
