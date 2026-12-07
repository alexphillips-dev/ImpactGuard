# Unraid 8 integration (future)

Unraid announced a new Fedora/uCore architecture, native Compose and a structured plugin permission system. As of 2026-11-04, the public announcement says developer tooling/docs are on the way and public beta is targeted for early 2027. **No manifest syntax, permission model implementation, or installable package is assumed here.**

When official SDK docs are available:

1. Read actual SDK docs/examples and capture version/release constraints.
2. Build an adapter and permissions manifest using *documented* syntax.
3. Prefer read-only declared capabilities for Docker, storage, VM metadata and WebGUI extension.
4. Keep the graph/impact/history/recovery engines unchanged.
5. Add native Compose dependency discovery where supported, validating desired vs actual state.
6. Run security, install and backward compatibility tests before asserting support.

Sources: https://unraid.net/blog/unraid-8-qa and https://unraid.net/blog/unraid-8-announced
