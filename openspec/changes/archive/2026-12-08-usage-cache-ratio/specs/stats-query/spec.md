## MODIFIED Requirements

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
