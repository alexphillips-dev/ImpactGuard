# Unraid 7 WebGUI adapter

ImpactGuard opens as a native WebGUI tab at `/ImpactGuard`. The package installs the page and assets under the WebGUI plugin directory and the Go executable under `/usr/local/libexec/impactguard`. It uses the source-verified Unraid session marker and expects the native PHP prepend to verify refresh CSRF before dispatch. The PHP adapter passes allowlisted routes and bounded parameters to a fixed local executable with no shell. No TCP listener is installed.

A short-lived collector reads fixed local Docker, libvirt and storage metadata. The Go bridge opens an owner-only graph snapshot and passes its descriptor to a short-lived analysis worker with root credentials and supplementary groups dropped. State under `/run/impactguard` is boot-local. The native adapter does not read user-supplied paths, execute host workload changes, or return raw collector subprocess output.

See the [Unraid package documentation](../../docs/integrations/UNRAID_DEV_PACKAGE.md) for stable and dev installation, build, lifecycle, and compatibility details.
