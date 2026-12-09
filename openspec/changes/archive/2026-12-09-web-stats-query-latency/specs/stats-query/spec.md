## ADDED Requirements

### Requirement: a stats query may skip bucket aggregation
The `stats.Query` struct MUST accept an optional `SkipBuckets bool` field. When `SkipBuckets` is true, `QueryStats` MUST NOT run the bucket aggregation and MUST leave the result's bucket rows and bucket totals empty. When `SkipBuckets` is false — the zero value — the behavior MUST be identical to a query that does not carry the field at all.

The session-detail aggregation and the totals MUST be unaffected by `SkipBuckets`: they MUST be computed exactly as they are for a query without the field, so that a caller which only needs the detail rows and the totals pays for neither the bucket aggregation nor its result set.

#### Scenario: skipping the bucket aggregation leaves the detail rows intact
- **WHEN** a caller invokes `QueryStats` with a query whose `SkipBuckets` field is set to true
- **THEN** the returned result carries the same session rows and the same totals as a query with the same parameters and `SkipBuckets` unset, and carries no bucket rows and no bucket totals

#### Scenario: the zero value preserves the existing behavior
- **WHEN** a caller invokes `QueryStats` with a query that does not set `SkipBuckets`
- **THEN** the bucket aggregation runs and the result carries the same bucket rows and bucket totals as before the field existed
