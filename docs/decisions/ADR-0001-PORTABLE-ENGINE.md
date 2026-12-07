# ADR-0001: Portable Go core with versioned Unraid adapters

**Status:** Accepted for starter, revisit at production packaging.

## Context

Unraid 7 uses a WebGUI/plugin integration model and has native GraphQL 7.2+; Unraid 8 is planning a new plugin SDK. A browser-only dependency mapper cannot safely inspect host storage/VM metadata, while a Python runtime on Unraid 7 cannot be assumed.

## Decision

Use a small Go standard-library core and a static embedded web preview for the starter. Versioned host adapters feed normalized graph data. Production integration authenticates via native WebGUI and isolates privileged collection. Core has no GraphQL-specific fields or WebGUI dependencies.

## Why

Fast startup, single native binary, deterministic tests, no dependency install on host, portability across OS releases, reasonable cross-compilation and clear privilege separation. It can be swapped/embedded later without rewriting graph semantics.

## Tradeoffs

Requires Go for development, root-level plugin packaging not yet validated, more code to implement structured SDK adapters. A future Unraid 8 native service model may replace the Go daemon while retaining the analysis library/contracts.

## Rejected alternatives

- Browser-only app with direct GraphQL API key: leaks credential to client and cannot cover all host metadata.
- Docker container as the only plugin: host filesystem/Docker socket access needed, and exposing socket becomes high privilege.
- Always-on root HTTP service: unnecessary attack surface and poor defense in depth.
- Immediate dependency on unreleased Unraid 8 SDK: invented contract risk.
