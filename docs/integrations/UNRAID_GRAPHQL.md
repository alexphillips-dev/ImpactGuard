# Optional native Unraid API status

ImpactGuard can attach additional status observations to disks, pools, running or stopped Docker containers, and VMs discovered in the local capture. Array state and disk slot status supplement the host storage collector. Container IDs and VM UUIDs match the current resource identity, and native observations keep their own fields and coverage. Existing configuration evidence remains available if any API connection, permission, query, or response fails.

## Enable on a supported host

1. In Unraid, create a dedicated API key with `ARRAY:READ_ANY`, `DOCKER:READ_ANY`, and `VMS:READ_ANY` permissions. Choose the resources you want to enrich. A key with only the Array permission, for example, still captures usable array results.
2. After ImpactGuard has captured inventory once, use the host's private root shell or editor to place the key alone in `/run/impactguard/unraid-api.key`. Use a root-owned regular file with mode `0600` or `0400`. The plugin's runtime directory is root-owned with mode `0700`.
3. Refresh ImpactGuard and check **Data coverage** for **Unraid API**. The key is held in the host's runtime directory for this boot. Re-provision it after a reboot to continue using this optional integration. Remove the local key file and revoke the API key in Unraid to turn the integration off.

The collector uses the stock `/var/run/unraid-api.sock` local Unix listener with a verified peer owner. The fixed HTTP operation targets `/graphql` through that descriptor. The Developer Sandbox may remain disabled. A missing socket, unexpected peer, or redirected response degrades the GraphQL observations. ImpactGuard's primary collectors continue through their original local interfaces. Key strings, raw service errors, API-only identity prefixes, and unmatched resources are discarded before producing a capture.

## Verified schema surface

| Unraid release | Bundled API | Verified source |
|---|---|---|
| 7.2.9 | 4.37.7 | [Release notes](https://docs.unraid.net/unraid-os/release-notes/7.2.9/), [pinned API schema](https://github.com/unraid/api/blob/250d366375f3f004e4c02e9db1aede5a7a629705/api/generated-schema.graphql), [native listener](https://github.com/unraid/api/blob/250d366375f3f004e4c02e9db1aede5a7a629705/api/src/unraid-api/main.ts) |
| 7.3.6 | 4.37.12 | [Release notes](https://docs.unraid.net/unraid-os/release-notes/7.3.6/), [pinned API schema](https://github.com/unraid/api/blob/023a3ca0cd8161120df1c068abe84b2cd3285b37/api/generated-schema.graphql), [native listener](https://github.com/unraid/api/blob/023a3ca0cd8161120df1c068abe84b2cd3285b37/api/src/unraid-api/main.ts) |
| 7.4.1 | 4.37.12 | [Release notes](https://docs.unraid.net/unraid-os/release-notes/7.4.1/), [pinned API schema](https://github.com/unraid/api/blob/023a3ca0cd8161120df1c068abe84b2cd3285b37/api/generated-schema.graphql), [native listener](https://github.com/unraid/api/blob/023a3ca0cd8161120df1c068abe84b2cd3285b37/api/src/unraid-api/main.ts) |

The fixed selections are `array { state disks { name status } }`, `docker { containers { id state } }`, and `vms { domains { id state } }`. Each source has an independent query in a shared bounded window so a disabled service or missing permission leaves the remaining observations usable. Status labels come from the selected schema enums. An operator-provided key on another Unraid release produces unavailable API coverage and keeps local capture available. Compatibility with those packages remains a host validation task. [Official API key documentation](https://docs.unraid.net/API/programmatic-api-key-management/)
