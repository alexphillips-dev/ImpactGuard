# Privacy checklist

- [ ] No plaintext API keys/tokens/passwords in graph, logs, fixtures or support bundle.
- [ ] Docker `Config.Env`, registry auth, VPN credentials and secrets excluded by default.
- [ ] Network hostnames/IPs and filesystem paths treated as sensitive host topology.
- [x] Diagnostics support exports always use a closed sanitized projection and keep recent browser operations in the page.
- [x] Redacted impact reports omit exact timestamps and the snapshot digest. Full operator reports require a separate explicit choice.
- [ ] Local-only, no telemetry/external request initiated by UI.
- [ ] Stored snapshots owned by service account, mode 0600, directory 0700.
- [ ] Rotation, retention, deletion and integrity checks documented.
- [ ] Incident reports and error outputs are sanitized.
- [ ] No Unraid credential in browser, localStorage, query string, or API response.
- [ ] User data / file contents / Docker logs / libvirt guest RAM never inspected.
- [ ] Real sample captures not committed to repository without anonymization.
- [ ] Threat model reviewed before packaging a host plugin.
