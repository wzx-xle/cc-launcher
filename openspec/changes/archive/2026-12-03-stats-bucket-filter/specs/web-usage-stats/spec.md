## MODIFIED Requirements

### Requirement: the dashboard exposes a JSON stats endpoint
`GET /api/stats` MUST return the usage aggregates for the requested window and filters as a single JSON object.

The endpoint MUST accept these query parameters:

- `window` — one of `24h`, `7d`, `30d`, `90d`; defaults to `7d`. `24h` MUST produce hourly buckets covering the current local day; `7d` / `30d` / `90d` MUST produce daily buckets covering the corresponding number of local calendar days. The window semantics MUST match the existing `ccl stats --day N` semantics exactly.
- `project` — a substring filter on the session's working directory.
- `provider` — a substring filter on the session's provider.
- `model` — a substring filter on the session's model.
- `group` — one of `session`, `project`, `provider`, `model`; defaults to `session`.

An unknown `window` or `group` value MUST be rejected with `400`.

The response MUST contain: `window`, `since`, `group_by`, `generated_at`, a `totals` object, a `sessions` array, a `buckets` array, and three share breakdowns (`projects`, `providers` and `models`) each carrying a name, token total, cost total, and the token and cost share of the window.

Every filter MUST apply to the `buckets` array as well as to `sessions` and `totals`, because the buckets are rendered as the trend chart beside those rows, and a chart that does not follow the filter the rows follow is misleading. The filter applied to the buckets MUST be the same filter the session rows are subject to.

The response MUST NOT expose raw metric labels. Metric labels carry host-identifying attributes (a user fingerprint, host architecture, OS version); the endpoint MUST emit an explicit field whitelist and MUST NOT pass through label data.

The endpoint MUST open the database read-only and MUST NOT block the daemon's writes, and MUST NOT require the OTLP ingestion path to be involved.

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

#### Scenario: the model filter narrows the result
- **WHEN** a client requests `GET /api/stats?model=MiniMax`
- **THEN** every row in `sessions` has a model containing `MiniMax`, and `totals` reflects only those rows
- **AND** every entry in `buckets` reflects only those rows

#### Scenario: the provider filter narrows the result
- **WHEN** a client requests `GET /api/stats?provider=minimax`
- **THEN** every row in `sessions` has a provider containing `minimax`, and `totals` reflects only those rows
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
- **THEN** the response's `providers` array holds one entry per provider, each with its token total, cost total and shares

#### Scenario: label data is not exposed
- **WHEN** a client requests `GET /api/stats`
- **THEN** no field of the response contains the metric label values (the user fingerprint, host architecture, or OS version)

#### Scenario: the endpoint reads without blocking the daemon
- **WHEN** the daemon is writing metrics while a client requests `GET /api/stats`
- **THEN** the request succeeds and returns promptly, with no lock contention error
