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
