# Testing

## Strategy

The library is tested through its public API with table-driven tests and runnable examples. The gate
sequence in `scripts/check` runs formatting, vet, tests with coverage, the documentation manifest,
the secret scan and the vulnerability scan.

## Conformance suite

The package `test/conformance` compares the real engine with the SQLite and DuckDB command-line tools.
No runner returns precomputed rows: the engine runner executes every query through `Engine.Query` and
scans the cursor.

- TPC-H: DuckDB (pinned and SHA-256 verified by `ci/conformance-setup.sh`) generates data with its
  `tpch` extension (`dbgen`) at scale factor 0.01. The data is exported to CSV and the same CSV is
  loaded into the engine, a SQLite database and a DuckDB database. Decimals are loaded as doubles and
  dates as text in all three systems. The 22 queries are TPC-H based queries limited to the SQL subset
  of the engine and to base tables.
- Differential: 10000 seeded queries over small tables with NULLs are run on all three systems and the
  results must be 100 percent identical. The seeded queries repeat: the run logs how many are distinct.
  They are sent to each tool in batches of 100, and 40 of them also one by one to check the batching.
- Results are normalized before comparison: NULL spellings, booleans as 1 and 0, numbers rounded to four
  decimals.
- The match count (for example `20/22`) is computed from the run and logged. The test fails when it is
  below the threshold of 20 or when a mismatching query is not listed below.
- Without `sqlite3` or `duckdb`, `go test ./...` skips the external comparison with a message starting
  `conformance: reference tool not found`. When `CI` or `FABRICA_CI` is set, a missing tool fails the run.

- The 22 queries Q1..Q22 are TPC-H-derived: simplified approximations restricted to the engine's SQL
  subset, not the official TPC-H query text. The matching count refers to these derived queries.
- Data comes from the `tpch` extension of the sha256-pinned DuckDB binary installed by
  `ci/conformance-setup.sh`. The extension itself is fetched with `INSTALL tpch` and is not separately
  checksummed (known limitation); CI needs network access.
- In CI the setup script only runs on linux/amd64; on any other host a missing tool fails the run.

The engine tests assume that `RegisterCSV` takes CSV without a header row and reads an empty field as NULL.

## Known conformance mismatches

The conformance test reads this section. Each mismatching query is a bullet of the form
`Q<number>: cause`. A query that mismatches without being listed here fails the test.

No mismatches are recorded.

## Local commands

Run `go run ./scripts/check` for every gate and `go test -cover ./...` for tests only.
