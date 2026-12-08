# Declare application dependencies

ImpactGuard can include dependencies you know about in its map and potential-impact reports. Declare them in a local file when a container relies on another container's application or when a reverse proxy serves a container.

1. In the Unraid terminal, create `/boot/config/plugins/impactguard/dependencies.json`. Use the exact container names shown on the Docker tab. The `from` container uses the `to` container.
2. Open **ImpactGuard** and select **Refresh**. Select the prerequisite in **Dependency Map** to see its dependents, or run a **Failure** scenario on it. Select a relationship to see its **Operator declaration** evidence.

```json
{
  "version": 1,
  "dependencies": [
    {"from": "radarr", "to": "sabnzbd", "relation": "requires"},
    {"from": "reverse-proxy", "to": "radarr", "relation": "routes_to"}
  ]
}
```

Use `requires` for an application dependency and `routes_to` for a proxy and its upstream. The catalog accepts up to 256 distinct entries and 64 KiB. Names are case-sensitive. The parent directory and file belong to the Unraid root user and must permit writes only by the owner. The reader accepts a regular file in the plugin directory. When editing an existing catalog, save a separate temporary file in the same directory and rename it over `dependencies.json` after checking the JSON.

Each declaration produces an inferred relationship between two uniquely named installed containers. The names are resolved again on every capture, so review the catalog after a rename or when reusing a container name for a different application. An absent or invalid catalog supplies no relationships. A successful capture with an incomplete match keeps the declarations it could resolve and reports partial coverage in **Diagnostics**. A stale or incomplete Docker inventory prevents new matches. To clear the declarations, set `dependencies` to `[]` and refresh.

Keep this file local. Use container names rather than URLs, credentials, or private notes. The collector reads this catalog and its available Docker inventory. Support diagnostics expose only aggregated status and evidence categories.

## Import reviewed Caddy upstreams

To include Caddy's static reverse proxy upstreams, save a reviewed copy of the relevant Caddy JSON routes in a separate file with a `.json` basename in the ImpactGuard boot-config directory. In `dependencies.json`, add a `caddy` object with the exact installed Caddy container name and that basename.

```json
{
  "version": 1,
  "dependencies": [],
  "caddy": {"container": "reverse-proxy", "file": "caddy-routes.json"}
}
```

For example, this `caddy-routes.json` excerpt declares one configured upstream. Preserve the standard Caddy JSON structure, and keep only the HTTP route information needed for discovery. [Caddy HTTP route source](https://github.com/caddyserver/caddy/blob/v2.10.2/modules/caddyhttp/routes.go), [Caddy upstream address source](https://github.com/caddyserver/caddy/blob/v2.10.2/modules/caddyhttp/reverseproxy/hosts.go)

```json
{
  "apps": {"http": {"servers": {"example": {"routes": [
    {"handle": [{"handler": "reverse_proxy", "upstreams": [{"dial": "radarr:7878"}]}]}
  ]}}}}
}
```

The file follows the same 64 KiB, ownership, and write-permission rules as the catalog. Matching covers a bare Docker container name with a numeric port when Caddy has one active user-defined Docker network and the upstream has an active attachment to that network. Imported links are inferred and identify the Caddy configuration as evidence. Dynamic upstreams, IP addresses, external host names, and targets without a unique match can leave this source partial. Keep the reviewed copy current when Caddy routes change. Use a manual declaration when you know a dependency the importer cannot match.
