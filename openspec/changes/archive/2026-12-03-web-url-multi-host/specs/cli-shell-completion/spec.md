## MODIFIED Requirements

### Requirement: completion covers the ccl web flags
`ccl __complete web ""` MUST print the flags of the `ccl web` subcommand (`--rotate / --open / --host / -h / --help`), one per line, and MUST exit 0.

#### Scenario: completing ccl web flags
- **WHEN** user invokes `ccl __complete web ""`
- **THEN** stdout shows `ccl web`'s flags (`--rotate / --open / --host / -h / --help`), one per line

#### Scenario: the web flag list stays in sync with the runtime flag set
- **WHEN** developer adds a new flag to the `ccl web` flag set via `fs.Bool(...)` / `fs.String(...)` / `fs.Var(...)`
- **THEN** `ccl __complete web ""` automatically includes it on the next invocation, with no separate completion configuration to update
