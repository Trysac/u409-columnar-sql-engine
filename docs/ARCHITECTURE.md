# Architecture

## Purpose

`github.com/Trysac/u409-columnar-sql-engine` is a small Go library whose only dependency is `u135-exporter-kit`: Embeddable columnar SQL query engine in Go with vectorized batch execution, a rule-based optimizer, CSV tables and three-valued NULL logic.

## Shape

```text
caller code --> package columnarsqlengine (repository root)
                    |
                    +-- pure functions, no I/O, no global mutable state
                    +-- internal/ (optional private helpers)
```

- **Public API**: every exported identifier of the root package. Unexported identifiers and
  `internal/` packages may change without a major version.
- **Errors**: engine errors are `*interfaces.EngineError` values with a stable `Code` (the
  `interfaces.Err*` constants, such as `syntax_error`, `table_not_found` or `limit_exceeded`) and a
  message; callers branch with `errors.As` and compare the code. The library never panics on
  input, prints or exits.
- **Side effects**: none. If a feature needs I/O, accept an interface (`io.Reader` or a small
  custom one) instead of opening resources, and record the choice in an ADR.

## Quality contract

`scripts/check` is the single definition of the gates; `fabrica.json` tells the factory and CI
how to run it. See [TESTING.md](TESTING.md).

## Decisions

Architecture decisions are recorded in [decisions/](decisions/) as numbered ADRs.
