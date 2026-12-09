# Security notes

## Threat model

This package performs execution of system commands, which introduces specific risks that are mitigated in the following ways:

- **Command Injection**: The `ExternalCLIRunner` constructs commands using `exec.Command`. It avoids shell interpretation by passing arguments as a slice. User-provided queries must be validated, and the system enforces `MaxQueryBytes` (65,536) to prevent excessive memory allocation or command-line buffer overflows.
- **Denial of Service**: The suite uses `context.Context` for all operations. If a query hangs or exceeds reasonable execution time, the caller is expected to cancel the context, which the suite respects at every loop iteration.
- **Dependency Risks**: The package uses only the standard library (`os/exec`, `encoding/csv`, `bytes`, etc.), minimizing the attack surface from third-party supply chains.

## Limits

- The suite does not provide isolation for the external binaries (e.g., sandboxing); they run with the permissions of the user executing the test. Ensure the environment running these tests is trusted.
- Only CSV output is supported; parsing non-standard output is not defended against.
