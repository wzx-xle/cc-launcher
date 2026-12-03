## MODIFIED Requirements

### Requirement: the dashboard exposes a JSON stats endpoint
`GET /api/stats` MUST return the usage aggregates for the requested window and filters as a single JSON object.

The endpoint MUST accept these query parameters:

- `window` — one of `24h`, `7d`, `30d`, `90d`; defaults to `7d`. `24h` MUST produce hourly buckets covering the current local day; `7d` / `30d` / `90d` MUST produce daily buckets covering the corresponding number of local calendar days. The window semantics MUST match the existing `ccl stats --day N` semantics exactly.
- `project` — an exact filter on the session's **project name**, i.e. the last path segment of the session's working directory. A value that itself contains path separators MUST be reduced to its last segment before matching, so that pasting a full path matches the project the dashboard displays.
- `provider` — an exact filter on the session's provider.
- `model` — an exact filter on the session's model.
- `group` — one of `session`, `project`, `provider`, `model`; defaults to `session`.

An unknown `window` or `group` value MUST be rejected with `400`.

The response MUST contain: `window`, `since`, `group_by`, `generated_at`, a `totals` object, a `sessions` array, a `buckets` array, and three share breakdowns (`projects`, `providers` and `models`) each carrying a name, token total, and the token share of the window.

Every filter MUST apply to the `buckets` array as well as to `sessions` and `totals`, because the buckets are rendered as the trend chart beside those rows, and a chart that does not follow the filter the rows follow is misleading. The filter applied to the buckets MUST be the same filter the session rows are subject to.

The response MUST NOT contain any cost figure. The cost carried by the underlying metrics is derived from official model pricing, which does not apply to the third-party models this tool is used with, so such a figure would be wrong rather than approximate; the response therefore carries no cost field at all — neither in `totals`, nor in `sessions`, nor in `buckets`, nor in the share breakdowns.

The filters MUST be exact, not substring matches: a provider filter MUST select the sessions whose provider equals the given value, and MUST NOT also select sessions whose provider merely contains it. The session count reported for the same filter MUST equal the number of rows the session list returns.

The response MUST NOT expose raw metric labels. Metric labels carry host-identifying attributes (a user fingerprint, host architecture, OS version); the endpoint MUST emit an explicit field whitelist and MUST NOT pass through label data.

The endpoint MUST open the database read-only and MUST NOT block the daemon's writes, and MUST NOT require the OTLP ingestion path to be involved.

#### Scenario: the response carries no cost figure
- **WHEN** a client requests `GET /api/stats`
- **THEN** no field of the response carries a cost amount or a cost share

#### Scenario: the default window is seven days
- **WHEN** a client requests `GET /api/stats` with no parameters
- **THEN** the response's `window` is `7d` and its `buckets` array holds 7 daily buckets

#### Scenario: the 24 hour window produces hourly buckets
- **WHEN** a client requests `GET /api/stats?window=24h`
- **THEN** the response's `buckets` array holds 24 hourly buckets for the current local day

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

### Requirement: the dashboard page renders the usage overview
`GET /ui` MUST serve a self-contained HTML page that renders, from the JSON endpoint:

- **KPI cards** — total input tokens, output tokens, cache-creation tokens, cache-read tokens, and session count for the selected window.
- **A trend chart** — token consumption over the window's time buckets, split by token type, drawn as stacked bars against a **single** value axis scaled to the largest bucket's total token count. The chart MUST NOT carry a second axis for another measure.
- **Share breakdowns** — the token share per project, per provider and per model.
- **A session table** — one row per session with its start time, project, provider, model, and the same token columns the terminal table shows.

These elements MUST be rendered in the usage view of the console, which is one of the console's three views; the console's structure is specified by `web-config-console`.

The page's assets MUST be embedded in the binary (no network fetch of scripts or stylesheets from the internet). The charts MUST be drawn as inline SVG, with no charting library. The page MUST remain readable on a narrow viewport, with the data tables scrolling horizontally inside their own container rather than widening the page.

The trend chart MUST show, on hover over a bar, the **complete breakdown of that time bucket** — the input, output, cache-creation and cache-read token counts, the bucket's total token count and its session count — in a single readout. Hovering MUST NOT require the pointer to land on one particular segment of a bar, and MUST NOT require the pointer to land on the bar itself rather than on the column the bar stands in.

The page MUST NOT display any cost figure. The cost carried by the underlying metrics is derived from official model pricing, which does not apply to the third-party models this tool is used with, so such a figure would be wrong rather than approximate; the page therefore shows no cost anywhere — not as a card, not as a chart series, not as a table column, and not in a hover readout.

The page MUST render a legible empty state when the selected window contains no usage.

#### Scenario: the page renders the KPI cards
- **WHEN** a client loads the dashboard and the window contains usage
- **THEN** the page shows the total token counts and the session count for that window

#### Scenario: the page renders the trend chart
- **WHEN** a client loads the dashboard with the default 7-day window
- **THEN** the page shows a chart with one bar group per day, each split into the four token types, drawn against a single value axis

#### Scenario: hovering a bar shows the whole bucket
- **WHEN** the user hovers a bar of the trend chart
- **THEN** a single readout shows that bucket's input, output, cache-creation and cache-read token counts, its total token count and its session count

#### Scenario: the readout does not depend on which segment is hovered
- **WHEN** the user hovers a bar at a height where only the cache-read segment is painted
- **THEN** the readout still shows the input, output and cache-creation counts of that bucket

#### Scenario: the page renders the session table
- **WHEN** a client loads the dashboard and sessions exist in the window
- **THEN** the page shows a table whose columns are the session start time, project, provider, model, and the four token counts

#### Scenario: the page renders the provider share
- **WHEN** a client loads the dashboard and sessions in the window ran on two distinct providers
- **THEN** the page shows a per-provider token share breakdown alongside the per-project and per-model ones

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
