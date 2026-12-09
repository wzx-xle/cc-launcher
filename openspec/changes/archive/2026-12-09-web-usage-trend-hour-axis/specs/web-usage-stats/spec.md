## ADDED Requirements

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
