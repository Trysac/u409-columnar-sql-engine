# Instrument EngineAPI with exporter-kit and verify SQL semantics via differential conformance testing

Status: accepted (generated, pending human review)

## Context

The columnar SQL engine requires a CLI executable with Prometheus metric exposition and a conformance suite that validates 22 TPC-H queries at scale 0.1 and 10000 random differential queries against SQLite and DuckDB CLIs without coupling the CLI or conformance harness to internal storage or execution implementation details.

## Decision

Wrap interfaces.EngineAPI with an InstrumentedEngine in internal/metrics backed by github.com/Trysac/u135-exporter-kit for Prometheus 0.0.4 exposition, and implement a deterministic TPC-H and differential query harness in test/conformance with build-tagged external CLI integration and pinned SHA-256 setup scripts.

## Consequences

Metrics collection is decoupled from query execution internals, local tests execute deterministically without external binaries or network access, and CI conformance jobs validate query results against SQLite and DuckDB CLIs.
