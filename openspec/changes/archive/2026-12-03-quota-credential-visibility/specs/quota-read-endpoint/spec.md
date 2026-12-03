## MODIFIED Requirements

### Requirement: the endpoint reports the quota in the same document as the quota command

The document the endpoint returns MUST carry the same fields as the document the quota command prints: the provider's name, the source that produced the quota, whether the quota is stale, the time at which the quota was fetched, the reason of the most recent failed refresh of that provider, and the list of dimensions.

The endpoint MUST reach the same verdict on staleness as the quota command reaches for the same provider, because both MUST derive it from the same recorded fetch time and the same refresh interval of that provider, including the fallback to 60 seconds when that interval cannot be read.

The endpoint MUST report a provider that declares no quota interface as distinct from a provider that declares one but has no quota recorded yet, so that a consumer can tell "this provider has no quota" from "the data is not ready".

The endpoint MUST read the quota from the local data file, through the same reader that tolerates that file being replaced while it is read.

#### Scenario: the document carries the same fields as the command's
- **WHEN** the endpoint serves a provider that has a recorded quota
- **THEN** the document it returns carries the provider's name, the source, the stale flag, the fetch time and the list of dimensions

#### Scenario: the stale verdict agrees with the command's
- **WHEN** the endpoint serves a provider whose recorded quota was fetched longer ago than that provider's refresh interval
- **THEN** the endpoint marks the quota stale, exactly as the quota command marks it stale

#### Scenario: a provider without a quota interface is reported apart from one without a record
- **WHEN** the endpoint is asked for a provider that declares no quota interface
- **THEN** the endpoint answers in a way that distinguishes that provider from one that declares a quota interface but has no quota recorded yet

#### Scenario: a provider without a recorded quota is reported as absent
- **WHEN** the endpoint is asked for a provider that has no recorded quota
- **THEN** the endpoint reports that no quota is recorded for it

#### Scenario: the failure reason is reported
- **WHEN** the endpoint serves a provider whose recorded quota carries the reason of its most recent failed refresh
- **THEN** the document it returns carries that reason, exactly as the quota command reports it
