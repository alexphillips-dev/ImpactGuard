# Security policy

Report security concerns privately to the repository owner. Exclude inventory dumps, paths, tokens, cookies, and host identifiers from public reports.

The native package uses the authenticated Unraid WebGUI and starts short-lived workers for fixed operations. Refresh requires Unraid's form CSRF check. Analysis receives the owner-only graph through a file descriptor under an unprivileged UID and GID. Standalone development mode is loopback-only. See the [threat model](docs/security/THREAT_MODEL.md) and [package verification](docs/integrations/UNRAID_DEV_PACKAGE.md).

The stock stable and dev installers use HTTPS to fetch a channel-specific manifest, then verify the versioned archive against its SHA-256. Independent manifest and payload authentication is available through the separately enrolled Ed25519 installation workflow. Hosts with an enrolled release key require the signed workflow. [Installer trust modes](docs/integrations/UNRAID_DEV_PACKAGE.md)
