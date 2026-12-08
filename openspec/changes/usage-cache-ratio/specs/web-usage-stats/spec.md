## MODIFIED Requirements

### Requirement: the dashboard exposes a JSON stats endpoint
`GET /api/stats` MUST return the usage aggregates for the requested window and filters as a single JSON object.

The endpoint MUST accept these query parameters:

- `window` — one of `today`, `yesterday`, `7d`, `30d`, `90d`, `custom`; defaults to `7d`. `today` MUST produce hourly buckets covering the current local day from its midnight up to the present moment. `yesterday` MUST produce hourly buckets covering the previous local day in full. `7d` / `30d` / `90d` MUST produce daily buckets covering the corresponding number of local calendar days ending with the current day. `24h` MUST remain accepted as an alias of `today`. The window semantics of `7d` / `30d` / `90d` MUST match the existing `ccl stats --day N` semantics exactly.
- `from` — a start date in `YYYY-MM-DD` form, interpreted as a local calendar day. It MUST be supplied when `window` is `custom` and MUST be ignored otherwise.
- `to` — an end date in `YYYY-MM-DD` form, interpreted as a local calendar day, **inclusive** of that whole day. It MUST be supplied when `window` is `custom` and MUST be ignored otherwise.
- `project` — an exact filter on the session's **project name**, i.e. the last path segment of the session's working directory. A value that itself contains path separators MUST be reduced to its last segment before matching, so that pasting a full path matches the project the dashboard displays.
- `provider` — an exact filter on the session's provider.
- `model` — an exact filter on the session's model.
- `group` — one of `session`, `project`, `provider`, `model`; defaults to `session`.

An unknown `window` or `group` value MUST be rejected with `400`.

When `window` is `custom`, the endpoint MUST reject with `400` a request whose `from` or `to` is missing, is not a real calendar date in `YYYY-MM-DD` form, names a `from` later than the `to`, names a `to` in the future, or spans more calendar days than the telemetry retention period allows — the interval's `to` MUST NOT be earlier than the earliest day still covered by the retention period. The rejection message MUST state which of these conditions was violated.

The response MUST contain: `window`, `since`, `group_by`, `generated_at`, a `totals` object, a `sessions` array, a `buckets` array, and three share breakdowns (`projects`, `providers` and `models`) each carrying a name, token total, and the token share of the window.
A share breakdown MUST NOT carry an entry named `未知` when that entry's token total is zero. The name is a placeholder standing for usage that could not be attributed to a dimension value; with no tokens there is nothing to attribute, and showing the placeholder next to real entries suggests unattributed usage that does not exist.

The placeholder MUST still be reported when its token total is greater than zero, because unattributed usage is itself a fact the reader needs. An entry whose name is a real dimension value MUST still be reported even when its token total is zero, because it states that the dimension was present in the window without consuming tokens.

The `totals` object, every entry of the `sessions` array and every entry of the `buckets` array MUST carry a `cache_ratio` field: the share of that entry's total tokens that its cache read tokens and its cache creation tokens account for, where the total tokens are the sum of the input, output, cache read and cache creation tokens of that entry. The value MUST be a number between zero and one, and MUST be null when the total tokens of that entry are zero, because a share of nothing is undefined rather than zero.

The share breakdowns MUST NOT carry a cache ratio. Those breakdowns report how much of the window each dimension value consumed, and a cache share of a dimension value is not what they report.

Every filter MUST apply to the `buckets` array as well as to `sessions` and `totals`, because the buckets are rendered as the trend chart beside those rows, and a chart that does not follow the filter the rows follow is misleading. The filter applied to the buckets MUST be the same filter the session rows are subject to.

The response MUST NOT contain any cost figure. The cost carried by the underlying metrics is derived from official model pricing, which does not apply to the third-party models this tool is used with, so such a figure would be wrong rather than approximate; the response therefore carries no cost field at all — neither in `totals`, nor in `sessions`, nor in `buckets`, nor in the share breakdowns.

The filters MUST be exact, not substring matches: a provider filter MUST select the sessions whose provider equals the given value, and MUST NOT also select sessions whose provider merely contains it. The session count reported for the same filter MUST equal the number of rows the session list returns.

The response MUST NOT expose raw metric labels. Metric labels carry host-identifying attributes (a user fingerprint, host architecture, OS version); the endpoint MUST emit an explicit field whitelist and MUST NOT pass through label data.

The endpoint MUST open the database read-only and MUST NOT block the daemon's writes, and MUST NOT require the OTLP ingestion path to be involved.

#### Scenario: the response carries no cost figure
- **WHEN** a client requests `GET /api/stats`
- **THEN** no field of the response carries a cost amount or a cost share

#### Scenario: the response carries the cache share of the totals
- **WHEN** a client requests `GET /api/stats` and the window's totals are 989,239 input tokens, 56,044 output tokens, 36,383,340 cache read tokens and no cache creation tokens
- **THEN** the `totals` object carries a `cache_ratio` of approximately `0.972`

#### Scenario: the response carries the cache share of every row and every bucket
- **WHEN** a client requests `GET /api/stats`
- **THEN** every entry of the `sessions` array and every entry of the `buckets` array carries a `cache_ratio` computed from that entry's own token counts

#### Scenario: an entry without tokens reports a null cache share
- **WHEN** a client requests `GET /api/stats` and an entry carries no tokens at all
- **THEN** its `cache_ratio` is null rather than zero, and the field is present rather than absent

#### Scenario: the share breakdowns carry no cache share
- **WHEN** a client requests `GET /api/stats`
- **THEN** no entry of the `projects`, `providers` or `models` arrays carries a cache ratio

#### Scenario: the default window is seven days
- **WHEN** a client requests `GET /api/stats` with no parameters
- **THEN** the response's `window` is `7d` and its `buckets` array holds 7 daily buckets

#### Scenario: the 24 hour window produces hourly buckets
- **WHEN** a client requests `GET /api/stats?window=24h`
- **THEN** the response's `buckets` array holds 24 hourly buckets for the current local day

#### Scenario: the today window produces hourly buckets for the current day
- **WHEN** a client requests `GET /api/stats?window=today`
- **THEN** the response's `window` is `today` and its `buckets` array holds hourly buckets running from the current local day's midnight up to the present hour

#### Scenario: the yesterday window produces hourly buckets for the previous day
- **WHEN** a client requests `GET /api/stats?window=yesterday`
- **THEN** the response's `window` is `yesterday` and its `buckets` array holds 24 hourly buckets covering the previous local day, with no bucket belonging to the current day

#### Scenario: a custom window produces daily buckets covering the requested interval
- **WHEN** a client requests `GET /api/stats?window=custom&from=2026-06-01&to=2026-06-30`
- **THEN** the response's `window` is `custom` and its `buckets` array holds one daily bucket for each day from 2026-06-01 through 2026-06-30, with no bucket outside that interval

#### Scenario: a custom window of a single day produces hourly buckets
- **WHEN** a client requests `GET /api/stats?window=custom&from=2026-06-01&to=2026-06-01`
- **THEN** the response's `buckets` array holds hourly buckets covering that one local day

#### Scenario: a custom window excludes usage outside the interval
- **WHEN** a client requests `GET /api/stats?window=custom&from=2026-06-01&to=2026-06-30` and sessions have metric activity both inside and after that interval
- **THEN** the response's `totals` and `sessions` reflect only the activity inside the interval, and the `buckets` array holds no bucket past 2026-06-30

#### Scenario: a malformed custom window is rejected
- **WHEN** a client requests `GET /api/stats?window=custom&from=2026-6-1&to=2026-06-30`
- **THEN** the response status is `400` and the error message names the malformed date

#### Scenario: a custom window with a reversed interval is rejected
- **WHEN** a client requests `GET /api/stats?window=custom&from=2026-06-30&to=2026-06-01`
- **THEN** the response status is `400`

#### Scenario: a custom window beyond the retention period is rejected
- **WHEN** a client requests `GET /api/stats?window=custom` with an interval ending earlier than the earliest day the telemetry retention period still covers
- **THEN** the response status is `400` and the error message states the retention period limit

#### Scenario: a custom window ending in the future is rejected
- **WHEN** a client requests `GET /api/stats?window=custom&from=2026-06-01&to=2999-01-01`
- **THEN** the response status is `400`

#### Scenario: an unknown window is rejected
- **WHEN** a client requests `GET /api/stats?window=7days`
- **THEN** the response status is `400`

#### Scenario: the project filter narrows the result
- **WHEN** a client requests `GET /api/stats?project=cc-launcher` and sessions exist under that working directory
- **THEN** every row in `sessions` and every entry in `totals` reflects only those sessions
- **AND** every entry in `buckets` reflects only those sessions, so that the trend chart and the session rows cover the same sessions

#### Scenario: the project filter matches the project name, not a path fragment
- **WHEN** a client requests `GET /api/stats?project=launcher` and the sessions' project names are `cc-launcher` and `other-project`
- **THEN** no session is returned, because `launcher` is neither a project name nor a session working directory in its entirety

#### Scenario: the project filter accepts a pasted path
- **WHEN** a client requests `GET /api/stats?project=/home/user/code/cc-launcher` and sessions exist under `/home/user/code/cc-launcher`
- **THEN** those sessions are returned, because the filter matches on the last path segment

#### Scenario: the model filter narrows the result
- **WHEN** a client requests `GET /api/stats?model=MiniMax-M3` and the sessions' models are `MiniMax-M3`, `MiniMax-M3.1-Flash` and `MiniMax-M3[1m]`
- **THEN** only the sessions whose model equals `MiniMax-M3` are returned, and `totals` reflects only those rows
- **AND** every entry in `buckets` reflects only those rows

#### Scenario: the provider filter narrows the result
- **WHEN** a client requests `GET /api/stats?provider=minimax` and the sessions' providers are `minimax`, `minimax-m3` and `minimax-m3.1-flash`
- **THEN** only the sessions whose provider equals `minimax` are returned, and `totals` reflects only those rows
- **AND** every entry in `buckets` reflects only those rows

#### Scenario: the buckets and the rows agree under a filter
- **WHEN** a client requests `GET /api/stats` with any of the `project`, `provider` or `model` filters
- **THEN** the sum of the token totals over the `buckets` array equals the sum of the token totals over the `sessions` array

#### Scenario: grouping by model is supported
- **WHEN** a client requests `GET /api/stats?group=model`
- **THEN** the `sessions` array holds one row per distinct model, and `group_by` is `model`

#### Scenario: grouping by provider is supported
- **WHEN** a client requests `GET /api/stats?group=provider`
- **THEN** the `sessions` array holds one row per distinct provider, and `group_by` is `provider`

#### Scenario: the provider breakdown is reported
- **WHEN** a client requests `GET /api/stats` and sessions ran on two distinct providers
- **THEN** the response's `providers` array holds one entry per provider, each with its token total and share

#### Scenario: label data is not exposed
- **WHEN** a client requests `GET /api/stats`
- **THEN** no field of the response contains the metric label values (the user fingerprint, host architecture, or OS version)

#### Scenario: the endpoint reads without blocking the daemon
- **WHEN** the daemon is writing metrics while a client requests `GET /api/stats`
- **THEN** the request succeeds and returns promptly, with no lock contention error
#### Scenario: the unknown placeholder is dropped when it carries no tokens
- **WHEN** a client requests `GET /api/stats` and the entry that would carry the unknown-dimension placeholder has a token total of zero
- **THEN** none of the response's `projects`, `providers` or `models` arrays holds an entry named `未知`

#### Scenario: the unknown placeholder is reported when it carries tokens
- **WHEN** a client requests `GET /api/stats` and sessions ran whose provider, model or working directory was never recorded
- **THEN** the response's `providers` array holds an entry named `未知` carrying those sessions' token total and share

#### Scenario: a named dimension with no tokens is still reported
- **WHEN** a client requests `GET /api/stats` and a provider was present in the window without consuming any tokens
- **THEN** the response's `providers` array holds an entry for that provider, with a token total of zero

### Requirement: the dashboard page renders the usage overview
`GET /ui` MUST serve a self-contained HTML page that renders, from the JSON endpoint:

- **KPI cards** — total input tokens, output tokens, cache-creation tokens, cache-read tokens, the cache share of the window, and session count for the selected window.
- **A trend chart** — token consumption over the window's time buckets, split by token type, drawn as stacked bars against a **single** value axis scaled to the largest bucket's total token count. The chart MUST NOT carry a second axis for another measure.
- **Share breakdowns** — the token share per project, per provider and per model.
- **A session table** — one row per session with its start time, project, provider, model, the same token columns the terminal table shows, and the cache share of that session.

These elements MUST be rendered in the usage view of the console, which is one of the console's three views; the console's structure is specified by `web-config-console`.

The page's assets MUST be embedded in the binary (no network fetch of scripts or stylesheets from the internet). The charts MUST be drawn as inline SVG, with no charting library. The page MUST remain readable on a narrow viewport, with the data tables scrolling horizontally inside their own container rather than widening the page.

The page's content area MUST be allowed to use the full width the viewport offers, up to a maximum width of 1400 pixels, so that the spare width of a wide screen is not left unused while the tables inside it are made narrower by the columns they carry.

The trend chart MUST show, on hover over a bar, the **complete breakdown of that time bucket** — the input, output, cache-creation and cache-read token counts, the bucket's total token count, the bucket's cache share and its session count — in a single readout. Hovering MUST NOT require the pointer to land on one particular segment of a bar, and MUST NOT require the pointer to land on the bar itself rather than on the column the bar stands in.
Every token type whose value in a bucket is greater than zero MUST be drawn as a segment of that bar, and such a segment MUST be at least one pixel tall. The segments of a bar MUST be drawn contiguously, with no gap between them. A segment whose proportional height is smaller than one pixel would otherwise be too thin to see against the segment below it, and the reader would then conclude that the bucket carries no such token type at all. The total height of a bar MUST remain proportional to the bucket's total token count.

The readout MUST lead with the bucket's **total token count**, before the per-type breakdown, because that total is the number the bucket is read for. The readout MUST report the bucket's **cache share** immediately after that total, so that the reader learns how much of the bucket is cache before reading the per-type breakdown. The readout MUST omit any row whose value is zero among the per-type breakdown rows, so that a bucket with no cache-creation tokens shows no cache-creation row. A bucket whose every value is zero MUST be reported as such rather than as an empty readout. The readout MUST lay its values out in a column whose values are right-aligned with one another, and whose labels are left-aligned with one another, so that the numbers of consecutive rows line up.

The page MUST NOT display any cost figure. The cost carried by the underlying metrics is derived from official model pricing, which does not apply to the third-party models this tool is used with, so such a figure would be wrong rather than approximate; the page therefore shows no cost anywhere — not as a card, not as a chart series, not as a table column, and not in a hover readout.

The share breakdowns MUST NOT show a cache share. Those breakdowns report how much of the window each dimension value consumed, and a cache share of a dimension value is not what they report.

The page MUST render a legible empty state when the selected window contains no usage.

#### Scenario: the page renders the KPI cards
- **WHEN** a client loads the dashboard and the window contains usage
- **THEN** the page shows the total token counts, the cache share of the window and the session count for that window

#### Scenario: the cache share card sits with the other cache cards
- **WHEN** a client loads the dashboard
- **THEN** the cache share card is rendered after the cache read card, among the cards of that row

#### Scenario: the page renders the trend chart
- **WHEN** a client loads the dashboard with the default 7-day window
- **THEN** the page shows a chart with one bar group per day, each split into the four token types, drawn against a single value axis

#### Scenario: hovering a bar shows the whole bucket
- **WHEN** the user hovers a bar of the trend chart
- **THEN** a single readout shows that bucket's input, output, cache-creation and cache-read token counts, its total token count, its cache share and its session count

#### Scenario: the readout does not depend on which segment is hovered
- **WHEN** the user hovers a bar at a height where only the cache-read segment is painted
- **THEN** the readout still shows the input, output and cache-creation counts of that bucket

#### Scenario: the readout leads with the bucket's total token count
- **WHEN** the user hovers a bar of the trend chart
- **THEN** the first value row of the readout carries the bucket's total token count, ahead of the per-type breakdown

#### Scenario: the readout reports the cache share right after the total
- **WHEN** the user hovers a bar of the trend chart
- **THEN** the value row that follows the total token count carries the bucket's cache share, and the per-type breakdown rows follow it

#### Scenario: the readout omits zero-valued rows
- **WHEN** the user hovers a bucket whose cache-creation token count is zero
- **THEN** the readout shows no cache-creation row, while the rows whose values are non-zero remain

#### Scenario: the readout aligns its values in a column
- **WHEN** the user hovers a bar of the trend chart
- **THEN** the values of the readout's rows share one right edge, and the labels of those rows share one left edge

#### Scenario: the page renders the session table
- **WHEN** a client loads the dashboard and sessions exist in the window
- **THEN** the page shows a table whose columns are the session start time, project, provider, model, the four token counts and the cache share of the session

#### Scenario: the page renders the provider share
- **WHEN** a client loads the dashboard and sessions in the window ran on two distinct providers
- **THEN** the page shows a per-provider token share breakdown alongside the per-project and per-model ones

#### Scenario: the share breakdowns show no cache share
- **WHEN** a client loads the dashboard
- **THEN** none of the three share breakdowns reports a cache share

#### Scenario: the page shows no cost figure
- **WHEN** a client loads the dashboard
- **THEN** no cost amount appears on the page — not as a card, a chart series, a table column, or a hover readout

#### Scenario: the page renders an empty state
- **WHEN** a client loads the dashboard and the selected window contains no usage
- **THEN** the page shows an explicit "no usage in this window" message rather than an empty chart

#### Scenario: the page needs no external asset
- **WHEN** a client loads the dashboard with no outbound network access
- **THEN** the page renders fully, with its script and stylesheet served from the daemon itself

#### Scenario: the page does not scroll horizontally on a narrow viewport
- **WHEN** the dashboard is viewed at a narrow viewport width
- **THEN** the page body does not scroll horizontally; wide tables scroll inside their own container

#### Scenario: the content uses the width a wide screen offers
- **WHEN** a client loads the dashboard on a viewport of 1920 pixels
- **THEN** the content area measures 1400 pixels wide, and the data tables inside it span that content area rather than being narrower

#### Scenario: the content follows a narrow viewport
- **WHEN** a client loads the dashboard on a viewport narrower than 1400 pixels
- **THEN** the content area is as wide as the viewport allows, and the page still does not scroll horizontally

#### Scenario: a token type with a small value is still drawn
- **WHEN** the user loads the dashboard and a bucket's cache-read count dwarfs its output count, so that the output segment's proportional height is smaller than one pixel
- **THEN** the output segment is still drawn, with a height of at least one pixel
