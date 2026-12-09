# stats-query Specification

## Purpose
TBD - created by archiving change usage-monitoring-via-otel. Update Purpose after archive.
## Requirements
### Requirement: ccl stats prints a table of session usage
`ccl stats` MUST open `~/.cc-launcher/telemetry.db` directly (no daemon HTTP) and print a human-readable table with one row per session. The table MUST include a `PROJECT` column derived from `filepath.Base(session.cwd)`.

The table's time window MUST be defined by **when the usage occurred**, not by when the session began: a session row MUST appear only if the session recorded at least one metric whose `captured_at` falls within the window, and the token columns for that row MUST sum only the metrics captured within the window. A session that started before the window but kept consuming tokens inside it MUST appear, with the tokens it consumed inside the window. The `STARTED` column MUST still report the session's real start time (which MAY precede the window).

Default window is the last 7 days. The table MUST include a `PROJECT` column derived from `filepath.Base(session.cwd)`. The `PROJECT` column MUST be empty for sessions whose working directory could not be resolved.

The window MUST be derived, not settable by an explicit start-date flag: without `--day` the window starts 7 days before the query time, and with `--day N` it starts at the local midnight of the oldest bucket day. There MUST NOT be a `--since` flag.

The table MUST include a `CACHE_PCT` column that reports, for each row, the share of that row's total tokens that the cache read tokens and the cache creation tokens account for, where the row's total tokens are the sum of its input, output, cache read and cache creation tokens. The value MUST be a percentage with one decimal place. A row whose total tokens are zero MUST report `-` in that column, because a share of nothing is undefined rather than zero.

The `CACHE_PCT` column MUST be the last column of the table, and the columns that precede it MUST keep their existing order.

The JSON output MUST carry a `cache_ratio` field on every entry of the `sessions` array, on the `totals` object and on every entry of the `bucket_rows` array: the share of that entry's total tokens that its cache read tokens and its cache creation tokens account for, where the total tokens are the sum of the input, output, cache read and cache creation tokens of that entry. The value MUST be a number between zero and one, and MUST be null when the total tokens of that entry are zero, because a share of nothing is undefined rather than zero.

The table MUST NOT include a cost column. The cost carried by the underlying metrics is derived from official model pricing, which does not apply to the third-party models this tool is used with, so such a figure would be wrong rather than approximate.

`--project <value>` MUST restrict the result to sessions whose **project name** — the last path segment of `session.cwd`, the same value the `PROJECT` column shows — equals the given value. A value that itself contains path separators MUST be reduced to its last segment before matching. The filter MUST be exact: it MUST NOT also select sessions whose working directory merely contains the value.

#### Scenario: stats table is readable
- **WHEN** user runs `ccl stats` after one Claude Code session
- **THEN** stdout contains a table with columns: `STARTED`, `PROJECT`, `PROVIDER`, `MODEL`, `IN`, `OUT`, `CACHE_CRE`, `CACHE_READ`, `CACHE_PCT`, with at least one row for that session

#### Scenario: the cache share column reports the share of the row
- **WHEN** user runs `ccl stats` and a row carries 989,239 input tokens, 56,044 output tokens, 36,383,340 cache read tokens and no cache creation tokens
- **THEN** that row's `CACHE_PCT` column reports `97.2%`, the share of the row's total tokens that the cache tokens account for

#### Scenario: the cache share column follows the row
- **WHEN** user runs `ccl stats` and the rows carry different cache shares
- **THEN** each row's `CACHE_PCT` column reports the share of that row's own tokens, and not the share of the table's total

#### Scenario: a row without tokens reports a placeholder
- **WHEN** user runs `ccl stats` and a row's token columns are all zero
- **THEN** that row's `CACHE_PCT` column reports `-`, and does not report `0%`

#### Scenario: the JSON output carries the cache share
- **WHEN** user runs `ccl stats --json`
- **THEN** every entry of the `sessions` array, the `totals` object and every entry of the `bucket_rows` array carries a `cache_ratio` field holding the share of that entry's own tokens that its cache tokens account for

#### Scenario: an entry without tokens reports a null cache share
- **WHEN** user runs `ccl stats --json` and an entry carries no tokens at all
- **THEN** its `cache_ratio` is null rather than zero, and the field is present rather than absent

#### Scenario: the window is derived rather than settable by a start date
- **WHEN** user runs `ccl stats` without `--day`
- **THEN** the window starts 7 days before the query time; there is no `--since` flag, and passing `--since` is rejected as an unknown flag

#### Scenario: stats --by-provider aggregates
- **WHEN** user runs `ccl stats --by-provider`
- **THEN** the table has one row per provider with sum of input/output tokens across all sessions

#### Scenario: stats --by-project aggregates by project name
- **WHEN** user runs `ccl stats --by-project` and sessions exist in 3 distinct projects
- **THEN** the table has 3 rows (one per project) with aggregated tokens; `PROJECT` column shows the basename of each session's cwd

#### Scenario: stats --project <name> filters by project name
- **WHEN** user runs `ccl stats --project cc-launcher` and the sessions' project names are `cc-launcher` and `other-project`
- **THEN** only the sessions whose project name is `cc-launcher` appear

#### Scenario: stats --project does not match a name fragment
- **WHEN** user runs `ccl stats --project launcher` and the sessions' project names are `cc-launcher` and `other-project`
- **THEN** no session appears, because `launcher` is not a project name

#### Scenario: stats --by-provider and --by-project are combinable
- **WHEN** user runs `ccl stats --by-provider --by-project`
- **THEN** the table has one row for each (provider, project) combination

#### Scenario: stats --json outputs structured data
- **WHEN** user runs `ccl stats --json`
- **THEN** stdout is a valid JSON object with `sessions: [...]` (each session has `project` field derived from cwd basename) and `totals: {...}`; pipeable to `jq`

#### Scenario: the table carries no cost column
- **WHEN** user runs `ccl stats`
- **THEN** stdout contains no cost column, and the JSON output carries no cost field

#### Scenario: usage outside the window is not counted
- **WHEN** a session recorded 100,000 input tokens on day 1 and 5,000 input tokens on day 3, and the window covers only day 3
- **THEN** the session's `IN` column shows `5,000`, not `105,000`; the row still appears because it had activity in the window

#### Scenario: a session started before the window still appears
- **WHEN** a session started 10 days ago and consumed tokens yesterday, and the window covers yesterday
- **THEN** the session appears in the table with only yesterday's tokens; its `STARTED` column shows the real start time 10 days ago

#### Scenario: sessions without in-window activity are omitted
- **WHEN** a session recorded metrics only before the window
- **THEN** it does not appear in the table

### Requirement: ccl stats handles the missing-db case
If `~/.cc-launcher/telemetry.db` does not exist (e.g., daemon never started), `ccl stats` MUST print a clear error and exit non-zero — NOT silently print empty results.

#### Scenario: db file does not exist
- **WHEN** user runs `ccl stats` and `~/.cc-launcher/telemetry.db` is missing
- **THEN** stdout says "no telemetry data yet; run `ccl` to start a session"; exit code is non-zero

#### Scenario: db exists but has no sessions
- **WHEN** user runs `ccl stats` and SQLite has no rows in `sessions`
- **THEN** stdout shows an empty table (no rows) with a "no data" hint; exit code 0

### Requirement: queries aggregate by metric name
`ccl stats` MUST aggregate the per-event `input_tokens` / `output_tokens` / `cache_creation_input_tokens` / `cache_read_input_tokens` into session totals.

All token and cost aggregation MUST be scoped by the metric's own `captured_at` timestamp (when the usage occurred), both for the session-detail table and for the time-bucket table. Time-bucket rows MUST be keyed by the metric's `captured_at` as well — for hourly buckets AND for daily buckets alike — so that a session spanning multiple days has its tokens distributed across the days the usage actually occurred, rather than being attributed entirely to the day the session began. The bucket table's `SESSIONS` column remains keyed by the session's start time (it counts sessions that *began* in that bucket); the token / cost columns are keyed by consumption time. The two are independent measures and MUST NOT be conflated.

When `--day N` is in effect, the session-detail aggregation and the bucket aggregation MUST cover exactly the same time window: the window MUST start at the local midnight of the oldest bucket day and end at the query time. The `since` field reported in `--json` output MUST reflect that window start.

#### Scenario: per-message tokens roll up to session totals
- **WHEN** a session has 10 assistant-message metrics each with `input_tokens=100`
- **THEN** the session row shows `IN=1000` (sum)

#### Scenario: cache tokens are shown separately
- **WHEN** a session has metrics with both `input_tokens` and `cache_creation_input_tokens`
- **THEN** the row shows distinct columns for both; no double-counting

#### Scenario: daily buckets are keyed by consumption time
- **WHEN** a session started on `2026-10-14` and its metrics were captured on `2026-10-14`, `2026-10-15`, and `2026-10-16`
- **THEN** in `ccl stats --day 7`, the `10-14`, `10-15`, and `10-16` bucket rows each carry the tokens captured on that date; the `10-14` row does NOT contain the `10-15` and `10-16` tokens

#### Scenario: detail totals and bucket totals agree
- **WHEN** user runs `ccl stats --day 7 --json` and compares the detail `totals` token fields with the sum of the `bucket_rows` token fields
- **THEN** the two are equal for every token field and for `cost_usd`

#### Scenario: --day N aligns the window to the bucket boundaries
- **WHEN** user runs `ccl stats --day 7 --json` at local time `2026-10-18 17:04`
- **THEN** the reported `since` is the local midnight of `2026-10-12` (`2026-10-12T00:00:00` local), and the bucket table contains exactly 7 daily buckets `10-12` … `2026-10-18`

#### Scenario: without --day the window is unchanged
- **WHEN** user runs `ccl stats --json` without `--day`
- **THEN** the reported `since` is 7 days before the query time, not midnight-aligned

### Requirement: ccl stats uses WAL-safe concurrent reads
`ccl stats` MUST NOT block waiting for the daemon's writes; SQLite WAL mode MUST allow concurrent reads while the daemon is the single writer.

#### Scenario: ccl stats runs while daemon is writing
- **WHEN** user runs `ccl stats` and the daemon is actively persisting metrics to the same SQLite file
- **THEN** `ccl stats` returns results in <500ms with no lock contention errors

#### Scenario: no daemon HTTP is involved
- **WHEN** user inspects `ccl stats` source code
- **THEN** there is NO HTTP client / no :4319 reference; ccl stats opens the SQLite file directly

### Requirement: stats query accepts an optional clock for deterministic time-sensitive results
The `stats.Query` struct MUST accept an optional `Clock func() time.Time` field. When `Clock == nil`, the package MUST fall back to `time.Now` (preserving current behavior); when `Clock != nil`, every internal `time.Now()` call in the stats query path (default 7-day window derivation, bucket since derivation, `QueryBucketSummary` current-hour resolution, today-start calculation) MUST route through the provided function instead. The `QueryBucketSummary(dbPath, kind, sinceMs, nowFn)` public function MUST accept `nowFn func() time.Time` as a 4th parameter; `nil` MUST mean "use `time.Now`". The public `TodayStartMillis()` function MUST keep its 0-arg signature (it remains a real-time helper for `ccl serve --status`); a private `todayStartMillisAt(now)` MUST back it.

The contract purpose is deterministic testing: tests that inject a mock clock via `collector.Store.WithClock` MUST be able to make stats queries (via `stats.Query{Clock: ...}` or the `nowFn` parameter) read the same mock time, eliminating the `smoke_test.go::a_day7_text_has_7_buckets_and_total` brittleness caused by stats paths silently diverging from the mocked collector clock.

The `--json` output and CLI behavior MUST be byte-identical whether the caller supplies a clock or not.

#### Scenario: Query.Clock = nil preserves the pre-change time.Now() behavior
- **WHEN** a caller constructs `stats.Query{Buckets: &n}` without setting `Clock` and invokes `QueryStats`
- **THEN** the package reads `time.Now()` for window derivation, bucket since, and `QueryBucketSummary` current-hour resolution; output and behavior are byte-identical to v0.13.0 (no `Clock` field in `Query`)

#### Scenario: Query.Clock routes all internal time reads through the function
- **WHEN** a caller constructs `stats.Query{Clock: func() time.Time { return fixedNow }}` and invokes `QueryStats` while real `time.Now()` advances
- **THEN** every internal time read in the query path (default 7-day window, bucket since, `QueryBucketSummary`, `todayStartMillisAt`) returns `fixedNow`; the output reflects `fixedNow`'s date / hour, NOT real `time.Now()`

#### Scenario: QueryBucketSummary nowFn parameter replaces the time.Now() inside
- **WHEN** a caller invokes `stats.QueryBucketSummary(dbPath, "day", sinceMs, func() time.Time { return fixedNow })`
- **THEN** the returned bucket skeleton uses `fixedNow`'s local calendar day for "today"; bucket label `09-30` (or whatever `fixedNow`'s date) appears in the result; no real `time.Now()` is consulted for current-day or current-hour resolution

#### Scenario: QueryBucketSummary with nil nowFn still uses time.Now()
- **WHEN** a caller invokes `stats.QueryBucketSummary(dbPath, "day", sinceMs, nil)`
- **THEN** behavior is identical to the pre-change `QueryBucketSummary(dbPath, "day", sinceMs)` (i.e., real `time.Now()` is used); no behavior regression

#### Scenario: --json output is byte-identical with or without Clock injection
- **WHEN** the same db is queried via `stats.Query{}` (no clock) and via `stats.Query{Clock: realTimeFn}` where `realTimeFn` returns `time.Now()`
- **THEN** the two `--json` outputs are byte-identical (same `since`, same `bucket_rows`, same `bucket_totals`, same field ordering); `Query.Clock` is not serialized into JSON output

#### Scenario: smoke test a_day7_text_has_7_buckets_and_total no longer depends on real today
- **WHEN** `TestStatsTimeBuckets` injects a fixed clock `now = 2026-09-30 17:30 local` into BOTH `collector.OpenStore(WithClock)` AND `stats.Query{Clock: ...}`, then runs `ccl stats --day 7`
- **THEN** the bucket table contains daily labels `09-24, 09-25, 09-26, 09-27, 09-28, 09-29, 09-30` regardless of real-world today's date; the test passes on any day of the year

### Requirement: ccl stats groups and filters by model
`ccl stats` MUST support aggregating by model and filtering by model, alongside the existing provider and project dimensions.

`--by-model` MUST produce one row per distinct model, with the summed input / output / cache-creation / cache-read tokens and cost across the sessions of that model. `--model <value>` MUST restrict the result to sessions whose model equals the value, and MUST apply the restriction to the totals as well as to the rows. The filter MUST be exact: it MUST NOT also select sessions whose model merely contains the value.

The filter MUST be applied at the query level (not by post-filtering already-aggregated rows), so that the reported totals equal the sum of the reported rows.

#### Scenario: --by-model aggregates by model
- **WHEN** user runs `ccl stats --by-model` and sessions exist with 2 distinct models
- **THEN** the table has 2 rows (one per model) with aggregated tokens / cost for that model, and the `MODEL` column shows the model name

#### Scenario: --model filters exactly
- **WHEN** user runs `ccl stats --model MiniMax-M3` and the sessions' models are `MiniMax-M3`, `MiniMax-M3.1-Flash` and `MiniMax-M3[1m]`
- **THEN** only the sessions whose model equals `MiniMax-M3` appear

#### Scenario: the model filter applies to the totals
- **WHEN** user runs `ccl stats --model MiniMax-M3 --json`
- **THEN** the `totals` object's token and cost fields equal the sum of the `sessions` array's corresponding fields

#### Scenario: --by-model and --model are combinable
- **WHEN** user runs `ccl stats --by-model --model MiniMax-M3`
- **THEN** the table has one row per distinct model matching the filter, and no row for a model outside the filter

### Requirement: ccl stats reports and filters by the session's provider
`ccl stats` MUST report, for each session, the provider that session ran on, and MUST support filtering by provider.

The provider of a session MUST be the provider recorded when the session was launched. It MUST NOT be the provider that is currently configured, because that would attribute past sessions to a provider they did not use.

`--provider <value>` MUST restrict the result to sessions whose provider equals the value, and MUST apply the restriction to the totals as well as to the rows, at the query level. The filter MUST be exact: it MUST NOT also select sessions whose provider merely contains the value.

A session whose provider is unknown MUST be reported with an empty provider, and MUST NOT be attributed to any configured provider.

#### Scenario: the provider column carries the launching provider
- **WHEN** a session was launched through `ccl` with the provider `minimax`, and `ccl stats` is run
- **THEN** the session's `PROVIDER` column shows `minimax`

#### Scenario: --provider filters exactly
- **WHEN** user runs `ccl stats --provider mini` and the sessions' providers are `minimax`, `minimax-m3` and `other`
- **THEN** only the sessions whose provider equals `mini` appear, and the totals reflect only those sessions

#### Scenario: the provider filter applies to the totals
- **WHEN** user runs `ccl stats --provider minimax --json`
- **THEN** the `totals` object's token and cost fields equal the sum of the `sessions` array's corresponding fields

#### Scenario: --provider and --project are combinable
- **WHEN** user runs `ccl stats --provider minimax --project cc-launcher`
- **THEN** only sessions matching both conditions appear, and the totals reflect only those sessions

#### Scenario: a session without a provider stays unattributed
- **WHEN** a session was not launched through `ccl` and no provider was recorded for it
- **THEN** its `PROVIDER` column is empty, and `--provider` filters never match it

### Requirement: a stats query may skip bucket aggregation
The `stats.Query` struct MUST accept an optional `SkipBuckets bool` field. When `SkipBuckets` is true, `QueryStats` MUST NOT run the bucket aggregation and MUST leave the result's bucket rows and bucket totals empty. When `SkipBuckets` is false — the zero value — the behavior MUST be identical to a query that does not carry the field at all.

The session-detail aggregation and the totals MUST be unaffected by `SkipBuckets`: they MUST be computed exactly as they are for a query without the field, so that a caller which only needs the detail rows and the totals pays for neither the bucket aggregation nor its result set.

#### Scenario: skipping the bucket aggregation leaves the detail rows intact
- **WHEN** a caller invokes `QueryStats` with a query whose `SkipBuckets` field is set to true
- **THEN** the returned result carries the same session rows and the same totals as a query with the same parameters and `SkipBuckets` unset, and carries no bucket rows and no bucket totals

#### Scenario: the zero value preserves the existing behavior
- **WHEN** a caller invokes `QueryStats` with a query that does not set `SkipBuckets`
- **THEN** the bucket aggregation runs and the result carries the same bucket rows and bucket totals as before the field existed

