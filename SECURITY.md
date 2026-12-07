# Security policy

Report security concerns privately to the repository owner. Exclude inventory dumps, paths, tokens, cookies, and host identifiers from public reports.

The native dev package uses the authenticated Unraid WebGUI and starts short-lived workers for fixed operations. Refresh requires Unraid's form CSRF check. Analysis receives the owner-only graph through a file descriptor under an unprivileged UID and GID. Standalone development mode is loopback-only. See the [threat model](docs/security/THREAT_MODEL.md) and [package verification](docs/integrations/UNRAID_DEV_PACKAGE.md).
