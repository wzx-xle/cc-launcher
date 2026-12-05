# telemetry-storage Specification

## Purpose
TBD - created by archiving change usage-monitoring-via-otel. Update Purpose after archive.
## Requirements
### Requirement: telemetry lives in a single SQLite file with WAL mode
All persisted metrics / session rows MUST go to a single SQLite file at `~/.cc-launcher/telemetry.db`. The database MUST be created (with schema) lazily on first write. **WAL mode MUST be enabled** (`PRAGMA journal_mode=WAL`) on every connection, so that `ccl stats` reads do not block the daemon's writes.

The file MUST be readable by `sqlite3` CLI for manual debugging.

#### Scenario: db is created on first event
- **WHEN** the daemon receives its first OTLP export and `~/.cc-launcher/telemetry.db` does not exist
- **THEN** the daemon creates the file, runs `CREATE TABLE IF NOT EXISTS` for all tables, runs `PRAGMA journal_mode=WAL`, and persists the event

#### Scenario: WAL is enabled on every open
- **WHEN** the daemon opens the SQLite file
- **THEN** it issues `PRAGMA journal_mode=WAL`; a subsequent `sqlite3 ~/.cc-launcher/telemetry.db "PRAGMA journal_mode"` returns `wal`

#### Scenario: db is reusable across daemon restarts
- **WHEN** the daemon is killed and restarted, and the SQLite file exists
- **THEN** the daemon opens the file (no re-create), re-enables WAL, continues persisting to existing tables

#### Scenario: db file is plain SQLite
- **WHEN** `sqlite3 ~/.cc-launcher/telemetry.db ".tables"` is run from the shell
- **THEN** it lists `events`, `metrics`, `sessions` — wait, no, it MUST list only `metrics`, `sessions` (logs/traces not stored)

#### Scenario: ccl stats reads while daemon writes
- **WHEN** `ccl stats` opens the SQLite file while the daemon is actively writing
- **THEN** `ccl stats` does NOT block; SQLite WAL allows concurrent reads + single writer

### Requirement: schema has two tables with stable contract
The schema MUST define `sessions` and `metrics` with the columns and indices specified in `design.md` §Decision 6. Schema changes MUST require an explicit migration (no silent column drops).

#### Scenario: tables and indices exist after first run
- **WHEN** the daemon starts on a fresh machine
- **THEN** the schema contains `sessions(id, started_at, ended_at, provider, provider_endpoint, cwd, model)`, `metrics(id, session_id, name, value, labels, captured_at)`, plus indices `metrics(session_id, captured_at)` and `sessions(cwd, started_at)`

#### Scenario: metric labels are stored as JSON
- **WHEN** a metric with multiple labels (`provider=deepseek`, `model=deepseek-chat`) is persisted
- **THEN** the `labels` column contains a JSON object with both keys; `ccl stats --json` round-trips without losing fields

#### Scenario: cwd is the project's working directory at session start
- **WHEN** a session runs with working directory `/home/zxwang/workspace/golang/cc-launcher` and the working directory can be resolved for that session
- **THEN** the `sessions.cwd` column stores the absolute path; `ccl stats` can group/filter by project (using `filepath.Base(cwd)` as the project name)

#### Scenario: cwd is empty when the working directory cannot be resolved
- **WHEN** a session's working directory cannot be resolved (no Claude Code session record found for it, and the launch carried no working directory)
- **THEN** the `sessions.cwd` column is left empty, the session row is still persisted, and `ccl stats` shows that session under an empty project name

#### Scenario: the launch context is stored on the session row
- **WHEN** a session is launched through `ccl` with provider `minimax` and endpoint host `api.minimax.cn`
- **THEN** the `sessions.provider` column stores `minimax` and the `sessions.provider_endpoint` column stores `api.minimax.cn`

#### Scenario: events table does NOT exist
- **WHEN** the daemon runs and any session produces events
- **THEN** `sqlite3 ~/.cc-launcher/telemetry.db ".tables"` does NOT list `events`; no log/trace data is persisted (logs/traces are explicitly dropped at HTTP layer)

### Requirement: writes are non-blocking on slow disk
A slow SQLite write MUST NOT cause the OTLP HTTP server to time out. Writes are queued and drained asynchronously; if the queue exceeds 10k events, oldest events are dropped (and a counter is logged) rather than blocking the receiver.

#### Scenario: disk stall does not reject incoming OTLP exports
- **WHEN** the SQLite write path is paused (e.g., disk full, fsync slow)
- **THEN** the HTTP server continues to accept and acknowledge OTLP exports; the queue depth is logged

#### Scenario: queue overflow drops oldest events
- **WHEN** the in-memory write queue exceeds 10k entries while disk is paused
- **THEN** the oldest entries are dropped; a `ccl stats --internal` shows the drop count; subsequent exports are still accepted

### Requirement: daemon flushes SQLite on shutdown
On `SIGTERM` (from `ccl serve --stop` or system), the daemon MUST finish the current batch of writes within 5s, then close the SQLite handle and exit 0.

#### Scenario: graceful shutdown via ccl serve --stop
- **WHEN** user runs `ccl serve --stop`
- **THEN** daemon receives SIGTERM, finishes pending writes (≤ 5s), closes DB, exits 0; subsequent `ccl stats` reports the daemon as stopped

#### Scenario: SIGKILL loses in-flight writes
- **WHEN** daemon is killed with SIGKILL during a write
- **THEN** SQLite's WAL recovers on next start; no full corruption, but the in-flight row may be lost (documented limitation, not a bug)

### Requirement: session start time reflects the real session start, not the last export time

The `sessions.started_at` column MUST hold the moment the session actually began, NOT the moment the daemon last received an OTLP export for it.

The daemon derives the start time from the telemetry payload itself:

- The `captured_at` of the session's `claude_code.session.count` metric is the authoritative observation of the session's creation, and MUST be used when present
- Otherwise, the earliest `captured_at` among the session's metrics in the same OTLP export batch is used as an approximation
- The daemon MUST NOT use the wall-clock time at which the export batch was received

Writing a session row MUST be idempotent with respect to `started_at`: when a session row already exists, the stored `started_at` MUST be replaced by the **minimum** of the stored value and the newly derived value, so that a later export batch can never move the start time forward. The write MUST use `INSERT ... ON CONFLICT(id) DO UPDATE` semantics (not `INSERT OR REPLACE`) so that the `started_at` clamp is applied while the remaining columns (`ended_at`, `provider`, `cwd`, `model`) continue to be refreshed as they are today.

Because the metric timestamps that precede the fix were already stored correctly, the daemon MUST repair existing rows on startup: it MUST set `sessions.started_at` to the minimum `captured_at` of that session's `claude_code.session.count` metric, falling back to the minimum `captured_at` of all of that session's metrics. The repair MUST run at most once per database, tracked via SQLite's `PRAGMA user_version`, and MUST be idempotent if executed again.

#### Scenario: session start time comes from the session.count metric
- **WHEN** the daemon receives an OTLP export containing a `claude_code.session.count` metric for session `S` whose datapoint timestamp is `1790664811109`
- **THEN** the `sessions` row for `S` has `started_at = 1790664811109`, regardless of when the export was received

#### Scenario: a later export batch does not move the start time forward
- **WHEN** session `S` was first seen in an export batch whose metrics are timestamped `1790664811109`, and a later export batch for the same session contains metrics timestamped `1790665211109`
- **THEN** the `sessions` row for `S` still has `started_at = 1790664811109` (the earlier of the two), NOT the later timestamp

#### Scenario: the start time survives a daemon restart
- **WHEN** the daemon is restarted and receives a new export batch for an existing session `S`
- **THEN** `sessions.started_at` for `S` is unchanged (still the original session start), and is not reset to the restart time or the new batch's timestamp

#### Scenario: existing rows are repaired on startup
- **WHEN** the daemon starts against a database whose `sessions.started_at` values were written by a version that recorded the last export time
- **THEN** the daemon updates each affected row to the session's earliest recorded metric timestamp, exactly once; a subsequent daemon start does not re-run the repair

#### Scenario: repair is idempotent
- **WHEN** the repair statement is executed twice against the same database
- **THEN** the resulting `sessions.started_at` values are identical to executing it once

#### Scenario: sessions without any metrics are left untouched
- **WHEN** the daemon starts and a session row exists whose `session_id` has no rows in the `metrics` table
- **THEN** that row's `started_at` is left unchanged (no NULL is written, and the row is not deleted)

### Requirement: the provider endpoint column is added by an explicit migration
The `sessions.provider_endpoint` column MUST be introduced through an explicit, idempotent schema migration driven by the schema version. The daemon MUST NOT drop or recreate existing tables or columns when adding it, and MUST NOT lose existing rows.

The migration MUST run automatically when the daemon opens a database written by an older version.

#### Scenario: an older database gains the column
- **WHEN** the daemon opens a database whose `sessions` table has no `provider_endpoint` column
- **THEN** the column is added, the existing session rows are preserved, and the schema version is advanced

#### Scenario: the migration is idempotent
- **WHEN** the daemon opens a database that already has the `provider_endpoint` column
- **THEN** the column is not added a second time and no error is raised

#### Scenario: existing rows keep their values
- **WHEN** a database with populated `provider` and `cwd` values is migrated
- **THEN** those values are unchanged after the migration

### Requirement: session rows are repaired in place without a schema change
Enriching the `sessions.cwd` column MUST NOT require a schema change and MUST NOT consume a one-shot repair marker. The repair MUST be driven by the data itself: it targets only rows whose `cwd` is empty.

This means a session row created after the repair has run is still eligible for a later repair, and running the repair repeatedly converges instead of repeating.

#### Scenario: the repair targets only empty cwd rows
- **WHEN** the repair runs against a database where some session rows already have a `cwd` and others have an empty `cwd`
- **THEN** only the rows with an empty `cwd` are candidates for repair; rows with a `cwd` are not touched

#### Scenario: the repair requires no schema change
- **WHEN** the repair runs against a database created by a version that predates cwd enrichment
- **THEN** no table is created, dropped, or altered, and the `sessions` table's column list is unchanged

#### Scenario: the repair does not consume a one-shot marker
- **WHEN** the repair runs, and afterwards a new session row with an empty `cwd` is written
- **THEN** that new row is still eligible for repair on a later run

#### Scenario: the repair preserves an already-known cwd
- **WHEN** the repair encounters a session row whose `cwd` is non-empty
- **THEN** the stored value is left unchanged

### Requirement: metric rows keep only a whitelist of label keys

Each row in the `metrics` table MUST store its `labels` as a JSON object holding only these keys: `type`, `model`, `ccl.provider`, `provider`. Every other key present on the incoming metric — including host-level constants such as `service.name`, `service.version`, `host.arch`, `os.type`, `os.version`, `terminal.type`, `query_source`, `effort`, the host fingerprint `user.id`, and the working directory `ccl.cwd` — MUST NOT be stored.

The keys that carry the session's own identity (`model`, `ccl.cwd`, `ccl.provider`) MUST still be extracted into the `sessions` table, so the session-scoped queries keep working.

A stored `labels` object MUST be a valid JSON object even when no whitelisted key is present.

#### Scenario: a metric with many attributes is stored with few labels

- **WHEN** the daemon receives a metric whose attributes carry `service.name`, `os.type`, `user.id`, `type` and `model`
- **THEN** the stored row's `labels` holds only `type` and `model`

#### Scenario: the session-scoped columns are unaffected

- **WHEN** the daemon receives a metric carrying `ccl.cwd` and `ccl.provider`
- **THEN** the `sessions` row for that session holds the `cwd` and `provider`, and the metric row's `labels` holds neither

#### Scenario: a metric with no whitelisted attribute is still stored

- **WHEN** the daemon receives a metric whose attributes carry no whitelisted key
- **THEN** the row is stored with `labels` equal to an empty JSON object

### Requirement: data older than the retention period is pruned

The daemon MUST delete every metric row whose `captured_at` is older than the retention period, and MUST delete every session row that started before the retention period and has no metric row left. The retention period MUST be 90 days.

Pruning MUST be based on when the data was captured, not only on when the session started: a session that started before the retention period but is still producing data MUST keep its recent metric rows and MUST keep its session row.

Pruning MUST also remove metric rows that belong to no session, so that rows which can never be attributed to a session do not accumulate forever.

The pruning MUST NOT VACUUM the database. The free pages it leaves behind MUST be reusable by later writes; reclaiming them for the file system is a separate, explicit action.

#### Scenario: old metric rows are removed

- **WHEN** a metric row was captured 100 days ago
- **THEN** the row is gone after pruning

#### Scenario: a long-running session keeps its recent data

- **WHEN** a session started 100 days ago still has metric rows captured yesterday
- **THEN** those recent metric rows and the session's row are still present after pruning

#### Scenario: a session without remaining data is removed

- **WHEN** a session started 100 days ago and all of its metric rows are older than the retention period
- **THEN** both its metric rows and its session row are gone

#### Scenario: metric rows without a session are removed

- **WHEN** a metric row has no matching session row
- **THEN** the row is removed once it is older than the retention period

#### Scenario: pruning does not shrink the file on its own

- **WHEN** pruning removes rows
- **THEN** the database file keeps its size and the freed pages are left available for later writes

#### Scenario: pruning runs repeatedly without side effects

- **WHEN** pruning runs twice in a row with no new data in between
- **THEN** the second run removes nothing and leaves the database unchanged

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

