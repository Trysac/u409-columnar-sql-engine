# Run the conformance suite on the real engine with generated TPC-H data

Status: accepted (generated, pending human review)

## Context

The conformance suite used a ReferenceRunner returning canned rows, a hardcoded 20/22 and no TPC-H data, so CI was green without proving that the engine agrees with SQLite and DuckDB.

## Decision

The engine runner drives the public EngineAPI (Query and cursor scan). TPC-H data comes from the tpch extension of the pinned, checksummed DuckDB binary at scale 0.01, is exported to CSV and loaded identically into the engine, SQLite and DuckDB. The match count is computed from the run and checked against a threshold in the test, and the expected mismatches are parsed from the 'Known conformance mismatches' section of docs/TESTING.md. Missing reference tools skip the test locally and fail it in CI (CI or FABRICA_CI).

## Consequences

A real engine regression or an undocumented mismatch fails CI. The external test needs sqlite3 and duckdb and several thousand CLI invocations. Decimals are compared as doubles rounded to four decimals, so exact decimal semantics are not verified. The harness assumes headerless CSV with empty-field NULL and *any scan targets in the engine API.
