## ADDED Requirements

### Requirement: bucket assignment uses precomputed local calendar boundaries
A metric MUST be assigned to a daily bucket by comparing its `captured_at` against that bucket's local-calendar-day interval `[start, end)`, and to an hourly bucket by comparing it against that bucket's local-calendar-hour interval `[start, end)`.

The intervals MUST be computed ahead of the query, one interval per bucket in the bucket skeleton, and MUST NOT be derived per metric row.

The assignment MUST place every metric in the same bucket the previous per-row local-time conversion placed it in. On a day when the local clock is moved back, so that one local clock time occurs twice, both occurrences MUST land in the same bucket. On a day when the local clock is moved forward, so that one local clock time does not occur, the affected bucket MUST be empty of the metrics that the surrounding buckets hold.

#### Scenario: a repeated local clock hour lands in one bucket
- **WHEN** the local clock is moved back so that `01:00` occurs twice on a given day, and metrics are captured during both occurrences
- **THEN** both occurrences land in the same `01:00` hourly bucket, and the daily bucket for that day carries their combined tokens

#### Scenario: a skipped local clock hour leaves the affected bucket empty
- **WHEN** the local clock is moved forward so that `02:00` does not occur on a given day, and metrics are captured in the surrounding hours
- **THEN** the `02:00` hourly bucket carries no tokens, and the daily bucket for that day carries the tokens of the surrounding hours

#### Scenario: bucket assignment is unchanged by the boundary computation
- **WHEN** the same set of metrics is assigned to buckets by the precomputed intervals and by the previous per-row local-time conversion
- **THEN** every bucket carries the same session count and the same token totals in both results
