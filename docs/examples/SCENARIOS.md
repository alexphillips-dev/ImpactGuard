# Worked maintenance scenarios (synthetic, not operational instructions)

## 1. Replace cache_apps NVMe

**Question:** “If the cache_apps pool fails or I remove it, what else is affected?”

Example graph: `container:MariaDB → pool:cache_apps`, `container:Vaultwarden → pool:cache_apps`, `service:passwords → container:Vaultwarden`, `vm:homeassistant → pool:cache_apps` and other examples. The report identifies direct/indirect paths, observed vs inferred, missing backup proof and source coverage. It must not assume a backup exists because a backup tool is installed. Check that any backup is **off** the disk being replaced. Generate a reviewed manual plan, capture configuration, relocate/recover according to Unraid-supported procedures, validate paths and services and document rollback.

**CLI:** `go run ./cmd/impactguard analyze -node pool:cache_apps -scenario failure`

## 2. Change bridge networking

Graph contains many `container → network:bridge` edges. This means removing/reconfiguring bridge can affect each attached container. It does **not** establish direct inter-container service dependencies. A separate explicit `Radarr → qBittorrentVPN` relation needs real endpoint evidence. Unraid 7.4 may persist additional networks through recreate; desired vs actual must be compared.

**CLI:** `go run ./cmd/impactguard analyze -node network:bridge -scenario network_change`

## 3. Update MariaDB

An update/restart may impact callers, but a configured database endpoint must be observed or marked inferred. Example `Adminer → MariaDB` observed (synthetic fixture); `Vaultwarden → MariaDB` is inferred. The report should explain the different certainty and warn operators to validate DB backup and schema migration compatibility. It must not attempt Docker image pulls or container recreation.

**CLI:** `go run ./cmd/impactguard analyze -node container:MariaDB -scenario update`

## 4. Move an application using `/mnt/user/appdata`

A bind mount under `/mnt/user` does not uniquely identify a physical pool. `fixtures/cases/ambiguous-share.json` deliberately leaves physical backing unresolved. A pool failure query should therefore **not** automatically claim Plex is impacted by cache_apps; the report should instead include a coverage warning and say that storage attribution is unknown. When a verified share rule/physical file mapping is available, the link may be added with evidence.

**CLI:** `go run ./cmd/impactguard analyze -fixture fixtures/cases/ambiguous-share.json -node pool:cache_apps -scenario failure`

## 5. qBittorrentVPN network/route change

A VPN container can be reachable on one network but not another; changing network attachment or VPN policy can break Radarr/Sonarr download client connectivity. Need explicit configured endpoint, not only shared network. Preflight should compare expected route/port and any `network_mode: service` or container dependency mechanism (if actually observed). Do not parse or display VPN credentials.

## 6. Unraid VM moved to new storage

Read libvirt XML for the VM disk(s), then resolve source paths to the actual pool with evidence. If VM disk is on `/mnt/user/domains`, resolver may need share policy plus path backing evidence. Show whether dependent services are declared; avoid guessing based on guest name. Plan is a manual checklist with verification and rollback, not a libvirt mutation.
