## ADDED Requirements

### Requirement: the model observed in the metrics is persisted on the session row
The `sessions.model` column MUST store the model name observed for that session in the telemetry it reported.

A later export batch MUST NOT erase a model name that is already known: a batch whose observations carry no model name MUST leave the column unchanged. A later export batch that does carry a model name MUST update the column, because a session may switch models while it runs.

#### Scenario: a session with token usage keeps its model name
- **WHEN** a session reports a `claude_code.token.usage` metric carrying the label `model` with the value `MiniMax-M3.1-Flash`
- **THEN** the `sessions.model` column stores `MiniMax-M3.1-Flash`

#### Scenario: a later export batch without a model name does not erase a known model
- **WHEN** a session whose `sessions.model` column already stores `MiniMax-M3.1-Flash` reports a later export batch whose metrics carry no `model` label
- **THEN** the `sessions.model` column still stores `MiniMax-M3.1-Flash`

#### Scenario: a later export batch with a model name updates the model
- **WHEN** a session whose `sessions.model` column stores `MiniMax-M3` reports a later export batch carrying the label `model` with the value `MiniMax-M3.1-Flash`
- **THEN** the `sessions.model` column stores `MiniMax-M3.1-Flash`

### Requirement: session rows are repaired with the model observed in their metrics
Session rows whose `model` column is empty MUST be repairable from the model name observed in their own metrics.

The repair MUST be **unbounded**. It MUST be **idempotent**: it only ever targets rows whose `model` is empty, so running it twice yields the same result, and a row created afterwards with an empty `model` remains eligible for a later run. It MUST NOT change the schema. It MUST leave rows whose `model` is already known unchanged.

A row whose metrics carry no model name MUST be left untouched — the model is not observable for that session, and no name may be invented for it.

#### Scenario: the repair fills the empty model rows
- **WHEN** the repair runs against a database whose session rows have an empty `model`, and those sessions' metrics carry a `model` label
- **THEN** those rows' `model` is updated to the observed model names

#### Scenario: the repair preserves an already-known model
- **WHEN** the repair runs against a database where some rows already have a `model`
- **THEN** those rows are left unchanged

#### Scenario: the repair leaves rows without an observable model untouched
- **WHEN** the repair runs against a database whose session rows have an empty `model` and whose metrics carry no `model` label
- **THEN** those rows keep an empty `model`

#### Scenario: the repair is idempotent
- **WHEN** the user runs the repair twice against the same database
- **THEN** the resulting `model` values are identical to running it once, and the second run reports nothing newly resolved

#### Scenario: the repair does not require the schema to change
- **WHEN** the repair runs against a database created by a version that predates the model column being populated
- **THEN** no table is created, dropped, or altered, and the `sessions` table's column list is unchanged
