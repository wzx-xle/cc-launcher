## MODIFIED Requirements

### Requirement: the dashboard page renders the usage overview
`GET /ui` MUST serve a self-contained HTML page that renders, from the JSON endpoint:

- **KPI cards** — total input tokens, output tokens, cache-creation tokens, cache-read tokens, and session count for the selected window.
- **A trend chart** — token consumption over the window's time buckets, split by token type, drawn as stacked bars against a **single** value axis scaled to the largest bucket's total token count. The chart MUST NOT carry a second axis for another measure.
- **Share breakdowns** — the token share per project, per provider and per model.
- **A session table** — one row per session with its start time, project, provider, model, and the same token columns the terminal table shows.

These elements MUST be rendered in the usage view of the console, which is one of the console's three views; the console's structure is specified by `web-config-console`.

The page's assets MUST be embedded in the binary (no network fetch of scripts or stylesheets from the internet). The charts MUST be drawn as inline SVG, with no charting library. The page MUST remain readable on a narrow viewport, with the data tables scrolling horizontally inside their own container rather than widening the page.

The trend chart MUST show, on hover over a bar, the **complete breakdown of that time bucket** — the input, output, cache-creation and cache-read token counts, the bucket's total token count and its session count — in a single readout. Hovering MUST NOT require the pointer to land on one particular segment of a bar, and MUST NOT require the pointer to land on the bar itself rather than on the column the bar stands in.
Every token type whose value in a bucket is greater than zero MUST be drawn as a segment of that bar, and such a segment MUST be at least one pixel tall. The segments of a bar MUST be drawn contiguously, with no gap between them. A segment whose proportional height is smaller than one pixel would otherwise be too thin to see against the segment below it, and the reader would then conclude that the bucket carries no such token type at all. The total height of a bar MUST remain proportional to the bucket's total token count.

The readout MUST lead with the bucket's **total token count**, before the per-type breakdown, because that total is the number the bucket is read for. The readout MUST omit any row whose value is zero, so that a bucket with no cache-creation tokens shows no cache-creation row. A bucket whose every value is zero MUST be reported as such rather than as an empty readout. The readout MUST lay its values out in a column whose values are right-aligned with one another, and whose labels are left-aligned with one another, so that the numbers of consecutive rows line up.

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

#### Scenario: the readout leads with the bucket's total token count
- **WHEN** the user hovers a bar of the trend chart
- **THEN** the first value row of the readout carries the bucket's total token count, ahead of the per-type breakdown

#### Scenario: the readout omits zero-valued rows
- **WHEN** the user hovers a bucket whose cache-creation token count is zero
- **THEN** the readout shows no cache-creation row, while the rows whose values are non-zero remain

#### Scenario: the readout aligns its values in a column
- **WHEN** the user hovers a bar of the trend chart
- **THEN** the values of the readout's rows share one right edge, and the labels of those rows share one left edge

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

#### Scenario: a token type with a small value is still drawn
- **WHEN** the user loads the dashboard and a bucket's cache-read count dwarfs its output count, so that the output segment's proportional height is smaller than one pixel
- **THEN** the output segment is still drawn, with a height of at least one pixel
