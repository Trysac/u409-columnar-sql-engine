# Testing

## Running

```sh
go test -v ./test/conformance          # Unit and logic tests
go test -tags=conformance ./test/conformance # Full integration suite (requires sqlite3/duckdb)
```

## Suite Coverage

- `TestTPCHAndDifferentialConformanceSuite`: Validates the `ReferenceRunner` and reporting logic for both TPC-H and differential test types.
- `TestNormalizationAndComparison`: Verifies `NormalizeCell` handles integers, floats, and NULL strings correctly, and that `EqualResults` catches mismatched structures.
- `TestErrorPathsAndLimits`: Asserts that the suite enforces input validation (e.g., non-positive scale, nil runners, query size limits) and context cancellation.
- `TestExternalCLIConformance`: The integration test that invokes `sqlite3` and `duckdb`. It uses the `conformance` build tag and skips cleanly if the required binaries are missing from the system path.
