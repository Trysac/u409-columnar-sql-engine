# conformance

[![Go Reference](https://pkg.go.dev/badge/github.com/Trysac/u409-columnar-sql-engine.svg)](https://pkg.go.dev/github.com/Trysac/u409-columnar-sql-engine)

This package implements a robust conformance testing suite for the columnar SQL engine. It provides automated verification against TPC-H benchmarks and differential testing queries, ensuring functional parity with established engines like SQLite and DuckDB.

## Problem

Validating SQL engine correctness is error-prone due to differences in output formatting, NULL handling, and type conversion across systems. Developers often rely on brittle shell scripts that fail to provide programmatic validation or structured error reporting. This package provides a Go-native conformance framework to automate query execution and result comparison.

## Install

```sh
go get github.com/Trysac/u409-columnar-sql-engine
```

## Usage

```go
import "github.com/Trysac/u409-columnar-sql-engine/test/conformance"

// Run a suite against an external SQLite binary
runner := &conformance.ExternalCLIRunner{
    EngineName: "SQLite",
    Binary:     "sqlite3",
    Args:       []string{"-csv", "-noheader", ":memory:"},
}
ctx := context.Background()
report, _ := conformance.RunTPCHSuite(ctx, 0.1, myEngine, runner, runner)
if !report.Passed() {
    fmt.Printf("Failed queries: %v\n", report.Mismatches)
}
```

## Public API Summary

- `QueryRunner`: Interface for executing SQL queries and returning string-based result sets.
- `RunTPCHSuite`: Executes the 22 TPC-H benchmark queries and reports matches/mismatches.
- `RunDifferentialSuite`: Runs random generated SQL queries to compare engine results against references.
- `ExternalCLIRunner`: Executes system binaries (e.g., `sqlite3`, `duckdb`) and parses CSV output.
- `NormalizeCell`: Standardizes scalar values (nulls, numbers) to allow safe comparison.
- `MaxQueryBytes`: 65,536 bytes limit per query.

## Why not shell scripts?

While shell scripts are simpler to write, they are difficult to maintain, do not handle cross-engine output normalization (like CSV vs. tab-delimited or NULL representation differences), and make programmatic pass/fail criteria enforcement significantly harder. This package allows integration of conformance testing directly into the Go build pipeline.

## Security

See [docs/SECURITY.md](docs/SECURITY.md).
