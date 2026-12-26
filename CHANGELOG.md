# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project
adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Conformance suite now runs the real engine against SQLite and DuckDB on generated TPC-H data and seeded differential queries, computes the match count from the run and reads known mismatches from docs/TESTING.md; the canned-row ReferenceRunner is removed.
- Export the engine from the root package (`New`, `Open`, `Engine`, `Options`, `DataType` and column types), so it can be used outside this module, with a runnable `Example`
- Added `cmd/columnarsqlengine` CLI with `u135-exporter-kit` Prometheus metrics (`internal/metrics`) and the TPC-H / 10000-query differential conformance suite (`test/conformance`, `ci/conformance-setup.sh`).
- Implement top-level columnar SQL Engine API, CSV table registration, query cursor, and golden query suite
- Implement physical query planner, rule-based optimizer, and EXPLAIN plan formatter with execution metrics.
- Add vectorized execution operators, expressions evaluator, three-valued logic, hash aggregation and join
- Add SQL lexer and recursive descent parser for SELECT queries, expressions, JOINs, and aggregations.
- feat(storage): implement CSV scanning, batch slicing into typed column vectors, table catalog, and MaxScanBytes limits
- Initial project structure from the factory utility template.
