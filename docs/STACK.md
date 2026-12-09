# Stack

## Used

| Tool | Why |
|---|---|
| Go Standard Library | Keeps the test suite dependency-free and portable. |
| os/exec | Required to interface with external SQL engines for differential testing. |
| encoding/csv | Used to standardize the output format from external CLIs. |

## Discarded

| Tool | Why not |
|---|---|
| testify | The package maintains a zero-dependency policy for the conformance suite. |
| External Test Frameworks | The suite requires precise control over CI job constraints and binary invocation. |
