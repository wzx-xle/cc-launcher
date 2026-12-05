## REMOVED Requirements

### Requirement: ccl serve --backfill runs the historical cwd backfill
**Reason**: The command now repairs the session `model` as well as the session `cwd`, so the old title ("the historical cwd backfill") no longer describes what it does. The behaviour is a superset, not a replacement.

**Migration**: The command keeps its name, its flag and its `cwd` behaviour unchanged; it additionally repairs the `model` column. No user action is required beyond running the same command.

## ADDED Requirements

### Requirement: ccl serve --backfill runs the historical session backfill
`ccl serve --backfill` MUST run the historical session backfill against `~/.cc-launcher/telemetry.db`: every session row whose `cwd` is empty gets resolved from Claude Code's own session records and written back, and every session row whose `model` is empty gets the model name observed in that session's own metrics written back.

Both repairs MUST be **unbounded** (the per-start bound of 500 rows applies only to the daemon's automatic startup backfill). They MUST be **idempotent**: they only ever target rows whose `cwd` / `model` is empty, so running it twice yields the same result, and a row created afterwards with an empty value remains eligible for a later run. They MUST NOT change the schema.

The command MUST report how many rows were resolved for each repair and how many could not be resolved, and MUST exit 0 when the backfill completes (a row that cannot be resolved is a normal outcome, not an error — the daemon may have been started before the launch context existed, Claude Code prunes old session records, and a session may have reported no model at all).

`--backfill` MUST be mutually exclusive with the other `ccl serve` actions (`--stop / --restore / --status / --restart`), like they are with each other.

#### Scenario: backfill fills the empty cwd rows
- **WHEN** user runs `ccl serve --backfill` against a database whose session rows have an empty `cwd`, and the resolver can resolve some of them
- **THEN** those rows' `cwd` is updated to the resolved values, and stdout reports the resolved and failed counts

#### Scenario: backfill fills the empty model rows
- **WHEN** user runs `ccl serve --backfill` against a database whose session rows have an empty `model`, and those sessions' metrics carry a `model` label
- **THEN** those rows' `model` is updated to the observed model names, and stdout reports the resolved and failed counts for the model repair

#### Scenario: backfill is idempotent
- **WHEN** the user runs `ccl serve --backfill` twice against the same database
- **THEN** the resulting `cwd` and `model` values are identical to running it once, and the second run reports nothing newly resolved

#### Scenario: backfill preserves an already-known cwd
- **WHEN** the user runs `ccl serve --backfill` against a database where some rows already have a `cwd`
- **THEN** those rows are left unchanged

#### Scenario: backfill preserves an already-known model
- **WHEN** the user runs `ccl serve --backfill` against a database where some rows already have a `model`
- **THEN** those rows are left unchanged

#### Scenario: backfill leaves rows without an observable model untouched
- **WHEN** the user runs `ccl serve --backfill` against a database whose session rows have an empty `model` and whose metrics carry no `model` label
- **THEN** those rows keep an empty `model`

#### Scenario: backfill does not require the schema to change
- **WHEN** the user runs `ccl serve --backfill` against a database created by a version that predates cwd enrichment
- **THEN** no table is created, dropped, or altered, and the `sessions` table's column list is unchanged

#### Scenario: backfill is mutually exclusive with the other serve actions
- **WHEN** user runs `ccl serve --backfill --stop` (or any combination with --restore / --status / --restart)
- **THEN** exit code is non-zero and stderr explains the conflict
