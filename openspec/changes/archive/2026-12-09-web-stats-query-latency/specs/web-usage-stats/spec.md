## ADDED Requirements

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
