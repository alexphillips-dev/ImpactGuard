# ADR-0002: Every dependency requires visible evidence and confidence

**Status:** Accepted.

## Decision

`From` requires `To`; confidence is observed or inferred; every edge has one or more provenance records. A network attachment is only a container → network edge. A pool failure walks reverse edges and carries uncertainty forward. A tested backup is a separate claim requiring restore proof.

## Rationale

Operators need to know what the software actually saw, not merely a polished dependency picture. Unsourced edges cause false positives; missing edges can cause outages. Visible coverage, evidence, and uncertainty reduce unsafe confidence.

## Consequences

More complex UI, source timestamps and graph normalization; cannot present a generic “all green” result. Requires collector schema discipline, tests and explicit source-specific semantics.
