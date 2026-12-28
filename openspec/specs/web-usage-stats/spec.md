# web-usage-stats Specification

## Purpose
TBD - created by archiving change web-usage-stats-ui. Update Purpose after archive.

## Requirements

### Requirement: the daemon serves the usage dashboard on its existing listener
The usage dashboard MUST be served by the already-running OTel daemon on the same listener it uses for OTLP ingestion. The dashboard MUST NOT require a second process, and MUST NOT occupy a second port.

The dashboard's HTTP surface MUST consist of:

- `GET /ui` — the dashboard page
- `GET /ui/<asset>` — the dashboard's static assets (script, stylesheet)
- `GET /api/stats` — the dashboard's JSON data endpoint

The dashboard page and its static assets are the console described by `web-config-console`; that capability specifies the additional read and write endpoints the console mounts, and those endpoints MUST be served by the same daemon on the same listener.

The OTLP ingestion routes (`/v1/metrics`, `/v1/logs`, `/v1/traces`) MUST keep their existing behavior and MUST NOT be affected by the dashboard routes.

Because the dashboard is hosted by the daemon, it is available exactly when the daemon is running. The daemon MUST NOT auto-exit when idle, so that a running daemon keeps serving the dashboard until it is explicitly stopped.

#### Scenario: the dashboard is reachable on the daemon's port
- **WHEN** the daemon is running and a client requests `GET /ui` on the daemon's port
- **THEN** the response is served by the daemon (not by a separate server process) and no additional port is opened

#### Scenario: the OTLP routes are unaffected
- **WHEN** the daemon is running and Claude Code posts an OTLP export to `/v1/metrics`
- **THEN** the export is parsed and persisted exactly as before the dashboard existed

#### Scenario: the dashboard stops when the daemon stops
- **WHEN** the user runs `ccl serve --stop` and then requests `GET /ui` on the daemon's port
- **THEN** the connection is refused, because the dashboard is hosted by the stopped daemon

#### Scenario: the console's endpoints share the daemon's listener
- **WHEN** the daemon is running and a client requests the provider list from `GET /api/providers` on the daemon's port
- **THEN** the response is served by the daemon on the same port that serves `/ui`, and no additional port is opened

### Requirement: dashboard access is protected by a token
The dashboard MUST NOT be readable without a secret token.

The token MUST be 32 bytes of cryptographically random data rendered as lowercase hex, and MUST be stored in `~/.cc-launcher/web-token` with file mode `0600`. The daemon MUST generate the token on first start when the file does not exist, and MUST write it atomically (temporary file plus rename).

Access MUST be established as follows:

1. A client requests `GET /ui?token=<token>`.
2. The server compares the supplied token against the stored token in constant time.
3. On a match, the server sets a session cookie and responds with a redirect to `/ui` with the query string removed.
4. Subsequent requests authenticate with the session cookie alone.

The session cookie MUST be `HttpOnly` and `SameSite=Lax`, MUST be scoped to the site path, and MUST carry an expiry. Its value MUST be a signed timestamp (an HMAC over the issuance time, keyed by the token) and MUST NOT contain the token itself in plaintext.

Rotating the token MUST invalidate every session cookie previously issued, because the cookie's signature is keyed by the token.

Unauthenticated requests MUST be rejected: the dashboard page and its static assets MUST respond `401` with a minimal HTML page explaining that a token is required and pointing at the command that prints the access URL; the JSON endpoint MUST respond `401` with a JSON error object.

The HTML page MUST offer a token entry form — a text input and a submit button — so that a user whose session has expired can enter the token and regain access without returning to the terminal. Submitting the form MUST use the same `GET /ui?token=<token>` access path. When the submitted token does not match, the page MUST state that the token is incorrect, MUST NOT set a session cookie, and MUST NOT leave the submitted token in the address bar or browser history. When the submitted token matches, the response MUST be the same redirect and session cookie as the URL access path.

#### Scenario: a token file is created on first start
- **WHEN** the daemon starts and `~/.cc-launcher/web-token` does not exist
- **THEN** the daemon creates it containing 64 lowercase hex characters, with file mode `0600`

#### Scenario: the token file is not regenerated on later starts
- **WHEN** the daemon starts and `~/.cc-launcher/web-token` already exists
- **THEN** the existing token is preserved byte-for-byte

#### Scenario: a valid token grants access and is then removed from the URL
- **WHEN** a client requests `GET /ui?token=<correct token>`
- **THEN** the response is a redirect to `/ui` without the token, and it sets a session cookie

#### Scenario: the session cookie authenticates later requests
- **WHEN** a client that obtained a session cookie requests `GET /api/stats` without any token parameter
- **THEN** the request is served with `200` and the JSON payload

#### Scenario: an invalid token is rejected
- **WHEN** a client requests `GET /ui?token=<wrong token>`
- **THEN** the response status is `401` and no session cookie is set

#### Scenario: a request without token or cookie is rejected
- **WHEN** a client requests `GET /api/stats` with neither a token parameter nor a session cookie
- **THEN** the response status is `401` and the body is a JSON object carrying an `error` field

#### Scenario: rotating the token invalidates existing sessions
- **WHEN** the user rotates the token and a client still holds a session cookie issued under the old token
- **THEN** the client's next request is rejected with `401`

#### Scenario: the token file is not world-readable
- **WHEN** the token file exists
- **THEN** its file mode is `0600` (readable and writable by the owner only)

#### Scenario: the unauthorized page offers a token entry form
- **WHEN** a client requests `GET /ui` without a valid session cookie or token
- **THEN** the response is `401` and the HTML page carries a text input named `token` and a submit button that submits to `/ui`

#### Scenario: submitting the correct token on the unauthorized page grants access
- **WHEN** the user enters the correct token into the form on the unauthorized page and submits it
- **THEN** the response is the redirect to `/ui` with a session cookie set, and the dashboard loads

#### Scenario: submitting a wrong token shows an error on the page
- **WHEN** the user enters a wrong token into the form on the unauthorized page and submits it
- **THEN** the response is `401` with no session cookie, the page states that the token is incorrect, and the submitted token is removed from the address bar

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

### Requirement: the dashboard supports window switching, filtering and refresh
The dashboard MUST let the user change the time window, filter by project, by provider and by model, and refresh manually.

The dashboard MUST offer the window presets `today`, `yesterday`, `7d` and `30d`, and MUST additionally let the user pick an arbitrary start and end date. The preset named `90d` MUST NOT be offered as a button, because the arbitrary date range replaces it.

The dashboard MUST present the date range in a single range control rather than in separate start and end inputs. The control MUST show the concrete dates of the interval currently in effect, formatted as `YYYY/MM/DD - YYYY/MM/DD`, and MUST show a single date when the start and the end fall on the same day. The control MUST be reachable and operable with the keyboard, and activating it MUST open a calendar panel.

The calendar panel MUST let the user choose the start date and the end date by activating a day cell, MUST let the user navigate between months, and MUST preview the interval while a day is hovered once the start date has been chosen. Choosing the end date before the start date MUST swap the two dates rather than report an error.

The panel MUST NOT apply the selection before the user confirms it. Cancelling the panel, pressing Escape or activating outside the panel MUST discard the selection entirely, leaving the interval in effect and the rendered view unchanged. Confirming the panel MUST apply the chosen interval, re-request the data and re-render the charts, the cards and the table.

The presets MUST act as shortcuts for the range control rather than as a mode of their own. Selecting a preset MUST apply its interval immediately and MUST show that interval's concrete dates in the range control, and MUST NOT clear the range. Choosing a range that coincides with a preset MUST mark that preset as selected, so that the range control, the preset buttons and the requested window always agree.

The requested window MUST be derived from the interval in effect: an interval that matches a preset MUST be requested with that preset's `window` value, and any other interval MUST be requested with `window=custom` carrying both dates. The data returned for a preset and for the equal custom interval MUST be identical.

Days outside the range the telemetry retention period still covers, and days in the future, MUST NOT be selectable in the calendar panel.

The dashboard MUST NOT poll for data on a timer. A data request MUST be issued when the user changes the window, applies a filter, clicks the refresh button, or brings the usage view back into view. When a filter or window changes, any in-flight data request MUST be cancelled so that a stale response cannot overwrite the newly selected view.

Each filter input MUST be clearable. A control MUST be offered that empties the input, drops that filter from the next request, and re-renders the view; the control MUST be absent while the input holds no value.

The filter inputs MUST divide the space left on the filter row between them, so that a long project, provider or model name fits without the page being widened.

The refresh button MUST report the generation time of the data it currently displays, without adding a separate element to the page's layout.

#### Scenario: changing the window reloads the data
- **WHEN** the user selects the `30d` window in the dashboard
- **THEN** the page re-requests the data with `window=30d` and re-renders the charts, the cards and the table

#### Scenario: the window presets cover today, yesterday, 7 days and 30 days
- **WHEN** the dashboard is rendered
- **THEN** the page offers a preset for today, a preset for yesterday, a preset for 7 days and a preset for 30 days

#### Scenario: the page offers no 90-day preset
- **WHEN** the dashboard is rendered
- **THEN** no preset button for 90 days is present

#### Scenario: the range control shows the interval in effect
- **WHEN** the dashboard is rendered with the `7d` window in effect
- **THEN** the range control shows the seven days ending today, formatted as `YYYY/MM/DD - YYYY/MM/DD`

#### Scenario: a single-day interval is shown once
- **WHEN** the dashboard is rendered with the `yesterday` window in effect
- **THEN** the range control shows that single day, formatted as `YYYY/MM/DD`, without repeating the date

#### Scenario: opening the calendar panel shows the interval in effect
- **WHEN** the user activates the range control
- **THEN** a calendar panel opens showing the days of the interval in effect, with the start and the end day marked

#### Scenario: confirming the panel requests the chosen interval
- **WHEN** the user chooses a start date and an end date in the calendar panel and confirms the panel
- **THEN** the page re-requests the data with `window=custom` carrying both dates, and re-renders the charts, the cards and the table

#### Scenario: cancelling the panel discards the selection
- **WHEN** the user chooses a start date and an end date in the calendar panel and then cancels the panel
- **THEN** the range control still shows the interval it showed before the panel was opened, no data request is issued, and the view is unchanged

#### Scenario: pressing Escape discards the selection
- **WHEN** the user chooses dates in the calendar panel and presses Escape
- **THEN** the panel closes, the interval in effect is unchanged, and no data request is issued

#### Scenario: choosing the end date before the start date swaps them
- **WHEN** the user chooses a later day first and an earlier day second in the calendar panel
- **THEN** the earlier day becomes the start of the interval and the later day becomes its end, and no error is reported

#### Scenario: choosing a range that coincides with a preset requests that preset's window
- **WHEN** the user chooses in the calendar panel exactly the seven days ending today and confirms the panel
- **THEN** the page re-requests the data with `window=7d` and carries no date range

#### Scenario: choosing a range that coincides with a preset marks it as selected
- **WHEN** the user chooses in the calendar panel exactly the seven days ending today and confirms the panel
- **THEN** the preset for 7 days is marked as selected

#### Scenario: selecting a preset shows its interval in the range control
- **WHEN** the user selects the `30d` preset
- **THEN** the range control shows the thirty days ending today, and the page re-requests the data with `window=30d`

#### Scenario: selecting a preset does not clear the range
- **WHEN** the user has chosen a custom interval and then selects a preset
- **THEN** the range control shows the preset's interval rather than becoming empty, and the next request carries the preset's window and no date range

#### Scenario: the calendar panel refuses days outside the retention period
- **WHEN** the user opens the calendar panel
- **THEN** days earlier than the earliest day the telemetry retention period still covers, and days later than today, are not selectable

#### Scenario: the range control is operable with the keyboard
- **WHEN** the user reaches the range control with the keyboard and activates it
- **THEN** the calendar panel opens, and pressing Escape closes it and returns the focus to the range control

#### Scenario: the project filter is applied
- **WHEN** the user types a project filter value and applies it
- **THEN** the next data request carries that value in the `project` parameter

#### Scenario: the model filter is applied
- **WHEN** the user selects a model in the filter control
- **THEN** the next data request carries that model in the `model` parameter

#### Scenario: the provider filter is applied
- **WHEN** the user selects a provider in the filter control
- **THEN** the next data request carries that provider in the `provider` parameter

#### Scenario: the manual refresh button reloads the data
- **WHEN** the user clicks the refresh button
- **THEN** the page re-requests the data and re-renders

#### Scenario: the dashboard does not poll on a timer
- **WHEN** the usage view is left on screen and the user does nothing
- **THEN** the page issues no further data requests on its own

#### Scenario: a filter input can be cleared
- **WHEN** the user activates the clear control of a filter input that holds a value
- **THEN** the input becomes empty, the next data request carries no value for that filter, and the view re-renders

#### Scenario: the clear control is absent while the input is empty
- **WHEN** a filter input holds no value
- **THEN** the input offers no clear control

#### Scenario: the filter inputs divide the filter row
- **WHEN** the dashboard is rendered
- **THEN** the three filter inputs share the space left on the filter row between them, so that a long model name fits without the page being widened

#### Scenario: the refresh button reports the data's age
- **WHEN** the dashboard has loaded data
- **THEN** the refresh button reports the generation time of that data, and the page shows no separate element for it

#### Scenario: a stale response does not overwrite the current view
- **WHEN** the user changes the window while a request for the previous window is still in flight
- **THEN** the late response of the previous request is discarded and does not re-render the view

### Requirement: ccl web is the entry point to the dashboard
The `ccl` CLI MUST provide a `web` subcommand that gives the user access to the dashboard.

- `ccl web` MUST ensure the daemon is running (starting it if it is not), then print the dashboard URL including the token. The printed URLs MUST include a loopback address and at least one LAN-reachable address.
- `ccl web` MUST print **at most five** dashboard URLs discovered from the machine's own network interfaces, counting the loopback address among them. The loopback address MUST always be printed and MUST NOT be displaced by additional interface addresses.
- `ccl web` MUST NOT print an address belonging to a container or virtual bridge interface — Docker bridges, container veth pairs, CNI and flannel bridges, libvirt / VMware / VirtualBox host bridges, and the Windows virtual adapters used by WSL and Hyper-V. Addresses belonging to physical interfaces, and to VPN or tunnel interfaces including WireGuard, MUST be printed.
- `ccl web --host HOST` MUST print one additional dashboard URL for each `HOST` given, carrying the same token and the daemon's port. The additional URLs MUST be printed in addition to the discovered ones and MUST NOT be subject to the five-URL limit. The flag MUST be repeatable.
- `ccl web --host HOST` MUST accept only a bare host name or an IPv4 address. A value carrying a scheme, a port, a path, userinfo or whitespace MUST be rejected with a usage error before any dashboard URL is printed.
- `ccl web --host HOST` MUST NOT print an additional URL whose host equals the host of an already printed URL.
- `ccl web --rotate` MUST regenerate the token, and MUST state that previously issued URLs and sessions are no longer valid.
- `ccl web --open` MUST open the dashboard URL in the system's default browser. When `--host` was given, it MUST open the URL of the first `--host` value; otherwise it MUST open the loopback URL.
- `ccl web` MUST also print the access token on a line of its own — carrying the token value only — so that the user can copy it directly, for example to paste it into the token form of the dashboard. `ccl web --rotate` MUST print the new token the same way.

`ccl serve --status` MUST also report the dashboard URL.

The `ccl web` command MUST NOT require the daemon to be running in order to print the URL or to rotate the token.

#### Scenario: ccl web prints the dashboard URL
- **WHEN** the user runs `ccl web` and the daemon is running
- **THEN** stdout contains a URL on the daemon's port whose query string carries the token

#### Scenario: ccl web prints one URL per reachable network interface
- **WHEN** the user runs `ccl web` on a machine whose network interfaces carry several distinct IPv4 addresses
- **THEN** stdout contains a dashboard URL for each of those addresses, plus one for the loopback address

#### Scenario: the printed URLs are capped
- **WHEN** the user runs `ccl web` on a machine with more than four reachable IPv4 addresses
- **THEN** stdout contains at most five dashboard URLs, one of which is the loopback address

#### Scenario: container and virtual bridge addresses are not printed
- **WHEN** the user runs `ccl web` on a machine that has a container bridge or a WSL / Hyper-V virtual adapter alongside a physical adapter
- **THEN** stdout contains no dashboard URL for the container bridge or the virtual adapter, and does contain one for the physical adapter

#### Scenario: an explicit host adds a URL beyond the cap
- **WHEN** the user runs `ccl web --host dashboard.example.com` on a machine that already reaches the five-URL cap
- **THEN** stdout contains the dashboard URL for `dashboard.example.com` in addition to the five discovered URLs

#### Scenario: several explicit hosts are all printed
- **WHEN** the user runs `ccl web --host a.example.com --host b.example.com`
- **THEN** stdout contains a dashboard URL for both `a.example.com` and `b.example.com`

#### Scenario: an explicit host carrying a scheme is rejected
- **WHEN** the user runs `ccl web --host https://dashboard.example.com`
- **THEN** the command fails with a usage error naming the offending value, and prints no dashboard URL

#### Scenario: an explicit host carrying a port is rejected
- **WHEN** the user runs `ccl web --host dashboard.example.com:8443`
- **THEN** the command fails with a usage error naming the offending value, and prints no dashboard URL

#### Scenario: an explicit host that repeats a discovered address is not printed twice
- **WHEN** the user runs `ccl web --host 127.0.0.1`
- **THEN** stdout contains the loopback dashboard URL exactly once

#### Scenario: ccl web starts the daemon when it is not running
- **WHEN** the user runs `ccl web` and the daemon's port is not reachable
- **THEN** the daemon is started and becomes reachable before the URL is printed

#### Scenario: ccl web works without a running daemon
- **WHEN** the user runs `ccl web` and the daemon cannot be started
- **THEN** the URL is still printed (with the token), and the failure to start the daemon is reported

#### Scenario: rotating the token invalidates the old URL
- **WHEN** the user runs `ccl web --rotate`
- **THEN** the stored token changes, and the output states that the previously issued URL and its sessions are no longer valid

#### Scenario: ccl web --open launches a browser
- **WHEN** the user runs `ccl web --open`
- **THEN** the system browser is invoked with the dashboard URL

#### Scenario: ccl web --open follows the first explicit host
- **WHEN** the user runs `ccl web --open --host dashboard.example.com`
- **THEN** the system browser is invoked with the URL for `dashboard.example.com` rather than the loopback URL

#### Scenario: serve --status reports the dashboard URL
- **WHEN** the user runs `ccl serve --status`
- **THEN** stdout includes the dashboard URL

#### Scenario: ccl web prints the token on its own line
- **WHEN** the user runs `ccl web`
- **THEN** stdout contains a line that holds only the access token, and the same line is printed after `ccl web --rotate` with the rotated token

### Requirement: the dashboard's stats endpoint performs a bounded number of database queries
`GET /api/stats` MUST NOT run the bucket aggregation more than once per request, MUST NOT run the session-detail aggregation more than once per request, and MUST retrieve the project / provider / model share breakdowns through a single database query rather than one query per breakdown.

The share breakdowns MUST carry the same values, in the same order, and the same number of entries as they carried before the consolidation. Each breakdown's grouping MUST remain the grouping the corresponding standalone query used: project shares grouped by the session's full working directory, provider shares grouped by the session's recorded provider value, model shares grouped by the session's model. The provider share breakdown MUST keep reporting the provider names it reported before, including the placeholder for usage that cannot be attributed to a provider.

The response MUST remain identical to the pre-consolidation response in every field apart from `generated_at`.

#### Scenario: a thirty-day request runs one bucket aggregation
- **WHEN** a client requests `GET /api/stats?window=30d`
- **THEN** the request performs exactly one bucket aggregation, and the response's `buckets` array holds 30 daily buckets

#### Scenario: the share breakdowns are retrieved with one query
- **WHEN** a client requests `GET /api/stats?window=30d`
- **THEN** the project, provider and model share breakdowns are retrieved through a single database query rather than one query per breakdown

#### Scenario: the consolidated share breakdowns carry the same values
- **WHEN** a client requests `GET /api/stats?window=30d` and the same database is queried through the previous, one-query-per-breakdown path
- **THEN** both responses carry the same `projects`, `providers` and `models` arrays — the same entries, in the same order, with the same token totals and the same token shares

#### Scenario: the provider share breakdown keeps its provider names
- **WHEN** the sessions in the window include sessions whose provider was recorded empty
- **THEN** the provider share breakdown reports the same provider names and the same placeholder entry it reported before the consolidation, with the same token totals

#### Scenario: the response is unchanged by the consolidation
- **WHEN** a client requests `GET /api/stats` and the same request is served by the pre-consolidation code path
- **THEN** every field of the two responses is identical apart from `generated_at`

### Requirement: the daemon records the per-phase duration of every stats request
The daemon MUST record, for every `GET /api/stats` request it serves, the wall-clock duration of each phase of the request — the session-detail aggregation, the share-breakdown query, the bucket aggregation and the session count — together with the requested window, the requested grouping, and the total duration of the request.

The record MUST be written to the daemon's log, so that a user reading the log can tell which phase of a slow request was responsible for the delay.

#### Scenario: every stats request is recorded
- **WHEN** the daemon serves any `GET /api/stats` request
- **THEN** the daemon's log carries exactly one phase-timing record for that request, naming the window, the grouping, the duration of each phase and the total duration

#### Scenario: a slow request's phases are visible in the log
- **WHEN** the daemon serves `GET /api/stats?window=30d` and the request takes longer than one second
- **THEN** the daemon's log carries a record whose per-phase durations account for the request's total duration, so the phase responsible for the delay can be identified

### Requirement: the usage trend chart labels every hour on the x axis
The dashboard's usage trend chart MUST draw one x-axis tick for every hour bucket it receives, when those buckets are hourly. The tick label MUST carry the hour only — the minute part MUST be omitted. A bucket that marks itself as the current hour MUST keep that marker on its tick label.

Daily buckets MUST keep their thinned tick spacing: drawing every day of a thirty-day window on the axis would overlap the labels.

When the axis is too narrow to hold one hourly label per bucket without the labels overlapping, the hourly axis MUST fall back to thinning the ticks.

The endpoint's response MUST NOT change: the `buckets` array, the bucket labels it carries, and every other field MUST stay exactly as they were.

#### Scenario: the hourly window shows a tick for every hour
- **WHEN** the dashboard renders the usage trend chart for the `today` window, whose buckets cover the twenty-four hours of the current local day
- **THEN** the chart's x axis carries twenty-four ticks, one per hour of that day

#### Scenario: the hourly window shows a tick for every hour of the previous day
- **WHEN** the dashboard renders the usage trend chart for the `yesterday` window
- **THEN** the chart's x axis carries twenty-four ticks, one per hour of the previous local day

#### Scenario: an hourly tick label carries the hour only
- **WHEN** the dashboard renders the usage trend chart for an hourly window and the bucket for five o'clock in the afternoon carries the label `17:00`
- **THEN** that bucket's tick label reads `17`, with no minute part

#### Scenario: the current hour keeps its marker on the axis
- **WHEN** the dashboard renders the usage trend chart for an hourly window and the bucket for the hour in progress carries the label `17:00*`
- **THEN** that bucket's tick label reads `17*`

#### Scenario: the daily window keeps its thinned ticks
- **WHEN** the dashboard renders the usage trend chart for the `30d` window, whose buckets cover thirty local days
- **THEN** the chart's x axis carries fewer ticks than buckets, and no two of its tick labels overlap

#### Scenario: a narrow axis thins the hourly ticks instead of overlapping them
- **WHEN** the dashboard renders the usage trend chart for an hourly window into an axis too narrow to hold one label per hour
- **THEN** the chart's x axis carries fewer ticks than buckets, and no two of its tick labels overlap

#### Scenario: the response is unchanged by the axis rules
- **WHEN** a client requests `GET /api/stats?window=today`
- **THEN** the response's `buckets` array carries the same entries, with the same labels, as it did before the axis rules changed

### Requirement: the dashboard exports its usage data as CSV

The daemon MUST expose `GET /api/stats/export`, which MUST return the usage data of the requested window and filters as a CSV file.

The endpoint MUST accept the same window and filter parameters as `GET /api/stats` — `window`, `from`, `to`, `project`, `provider` — and MUST resolve them exactly as that endpoint does, so that an export covers exactly the data of that window. The endpoint MUST NOT accept a `group` parameter: the granularity of the export is stated by `by`.

The endpoint MUST accept a `by` parameter whose value is `bucket` or `session`, and MUST reject any other value — a missing one included — with `400`.

`by=bucket` MUST return one row per hour of the window that carries usage, in reverse chronological order — the most recent hour first. An hour whose input, output, cache creation and cache read counts are all zero MUST NOT have a row: the file is a table of usage, and a row of zeros carries no information. The hourly rows of the export, aggregated by their local day, MUST carry the same totals as the daily aggregation of the same window.

`by=session` MUST return one row per session of the window: every session of that window, in reverse chronological order — the most recent session first.

The response MUST carry the content type `text/csv; charset=utf-8` and a `Content-Disposition` header naming the file, and the file name MUST carry the calendar days the window covers.

The file MUST begin with a UTF-8 byte order mark, so that a spreadsheet application opens the file with its Chinese column names and its text intact.

Every field MUST be wrapped in double quotes when it contains a comma, a double quote, a carriage return or a line feed, and an embedded double quote MUST be doubled.

The header row MUST name the columns in Chinese. A bucket row MUST carry the bucket's local timestamp, the session count, the four token counts, the total token count and the cache ratio. A session row MUST carry the session's start timestamp, the session identifier, the project, the provider, the model, the four token counts, the total token count and the cache ratio.

A cache ratio MUST be written as the number between zero and one, and MUST be left empty when the row's total token count is zero, because a share of nothing is undefined rather than zero.

The session rows MUST NOT carry a session whose model is empty and whose total token count is zero. Such a session consumed nothing, and its model is unknown because the model attribute is reported together with the token usage — a file listing it lists sessions that say nothing about usage. The check MUST be made on the session's stored model value, not on the displayed placeholder that stands for an unknown dimension, so that a model actually named `未知` is not mistaken for an unknown one. A session with an empty model and a non-zero token count MUST still be carried, and so MUST a session with a named model and a zero token count.

The dashboard MUST offer the export as two buttons at the head of its session table — one exporting by bucket, one exporting by session. Each button's link MUST state the window as the concrete calendar days the dashboard is currently showing, so that the export covers exactly the range on screen even when the dashboard is left open across midnight, and so that the same link yields the same file every time. A button MUST be disabled while the view it exports holds no rows.

#### Scenario: the bucket export carries one row per hour that has usage
- **WHEN** a client requests `GET /api/stats/export?by=bucket&window=7d`
- **THEN** the file carries a header row and one row for each hour of the seven days the window covers that carries usage, and no row for an hour without usage

#### Scenario: an hour without usage has no row
- **WHEN** a client requests `GET /api/stats/export?by=bucket&window=7d` and one of the window's hours carries no tokens at all
- **THEN** that hour has no row in the file

#### Scenario: the bucket export lists the most recent hour first
- **WHEN** a client requests `GET /api/stats/export?by=bucket&window=7d` and the file carries more than one row
- **THEN** the time of each row is earlier than or equal to the time of the row above it

#### Scenario: the hourly rows aggregate into the window's daily totals
- **WHEN** a client requests `GET /api/stats/export?by=bucket&window=7d` and groups the file's rows by their local day
- **THEN** each day the file carries totals equal to the daily totals of the same window, and a day the file does not carry is a day without usage

#### Scenario: the session export carries the session identifier
- **WHEN** a client requests `GET /api/stats/export?by=session&window=7d`
- **THEN** every session row carries the identifier of the session it reports

#### Scenario: a session without a model and without tokens is left out
- **WHEN** a client requests `GET /api/stats/export?by=session&window=7d` and one of the window's sessions has an empty model and no tokens at all
- **THEN** that session has no row in the file

#### Scenario: a session without a model but with tokens is kept
- **WHEN** a client requests `GET /api/stats/export?by=session&window=7d` and one of the window's sessions has an empty model and a non-zero token count
- **THEN** that session has a row in the file

#### Scenario: a named model without tokens is kept
- **WHEN** a client requests `GET /api/stats/export?by=session&window=7d` and one of the window's sessions has a named model and no tokens at all
- **THEN** that session has a row in the file

#### Scenario: the file opens in a spreadsheet with its Chinese column names intact
- **WHEN** a client requests `GET /api/stats/export?by=bucket&window=7d`
- **THEN** the first three bytes of the file are the UTF-8 byte order mark and the first line names the columns in Chinese

#### Scenario: a field containing a comma is quoted
- **WHEN** a client requests `GET /api/stats/export?by=session&window=7d` and one of the window's sessions has a project name that contains a comma
- **THEN** that field is wrapped in double quotes and the file keeps one row per session

#### Scenario: an unknown granularity is rejected
- **WHEN** a client requests `GET /api/stats/export?by=hour&window=7d`
- **THEN** the endpoint responds with `400` and names the two granularities it accepts

#### Scenario: the export carries no cost figure
- **WHEN** a client requests `GET /api/stats/export?by=session&window=7d`
- **THEN** no column of the file carries a cost amount or a cost share

#### Scenario: the dashboard's export button names the days on screen
- **WHEN** the dashboard shows the seven days ending today and the reader follows the export button of the session table
- **THEN** the link it points at names those seven days as its start and end date

#### Scenario: the export button is disabled while there is nothing to export
- **WHEN** the dashboard shows a window that holds no session rows
- **THEN** the export button of the session table is disabled
