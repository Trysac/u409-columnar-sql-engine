# Architecture

## Purpose

`test/conformance` provides a structural framework for validating the columnar SQL engine against known-good SQL reference implementations.

## Shape

```text
conformance suite
    |
    +-- ExternalCLIRunner: Wraps system CLI binaries (sqlite3, duckdb) via exec.Command.
    +-- ReferenceRunner: In-memory simulation for unit testing the test suite itself.
    +-- Logic Layer: Normalization, TPC-H query definitions, and LCG-based random generation.
```

- **Public API**: Defined by the `QueryRunner` interface and the suite execution functions `RunTPCHSuite` and `RunDifferentialSuite`.
- **Normalization**: Every result set is run through `NormalizeCell` to ensure that integers, floats, and NULL types are comparable regardless of the underlying engine's output format.
- **Validation**: The suite enforces strict equality using `EqualResults`, which performs deep comparison on the normalized 2D string arrays.
