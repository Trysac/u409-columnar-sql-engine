# Project record

## Objective

Implement the CI conformance testing suite comparing TPC-H (22 queries, scale 0.1) and 10,000 random differential queries against SQLite and DuckDB CLIs.

## Scope

- Definition of the TPC-H benchmark queries compatible with the target engine.
- Implementation of the `QueryRunner` interface and `ExternalCLIRunner`.
- Implementation of the `RunTPCHSuite` and `RunDifferentialSuite` logic.
- Normalization logic to compare outputs across different SQL dialects.

## Out of Scope

- Modifying the underlying SQL engine logic (this package is purely for testing/verification).
- Supporting non-CSV output formats from external engines.
- Developing a full-featured SQL parser for the reference implementations.

## Factory run columnar-sql-engine-cli-conformance (measured from API usage)

| Date (UTC) | Phase | Model | Batch | Input | Output | Cache write | Cache read | Cost (USD) |
|---|---|---|---|---|---|---|---|---|
| 2026-12-09 | generation | google/gemini-4-argon | yes | 8169 | 21863 | 0 | 0 | 0.4699 |
| 2026-12-09 | fix-1 | google/gemini-3.8-flash | no | 49063 | 211 | 0 | 141974 | 0.0482 |
| 2026-12-09 | fix-2 | google/gemini-3.8-flash | no | 352691 | 2282 | 0 | 405893 | 0.3035 |
| 2026-12-09 | fix-3 | google/gemini-3.8-flash | no | 446781 | 1428 | 0 | 261799 | 0.3601 |
| 2026-12-09 | audit | google/gemini-3.8-flash | no | 29621 | 10 | 0 | 0 | 0.0223 |
| 2026-12-09 | docs | google/gemini-3.1-flash-lite | no | 14172 | 1995 | 0 | 0 | 0.0065 |

Total: $1.2106. Prices: vertex line, as measured by its adapter. Providers serve the current version of each model id, so the date tells which version answered; versions, launch stages and price sources per line are in the factory's model register (docs/MODELS.md).
