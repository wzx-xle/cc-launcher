## MODIFIED Requirements

### Requirement: the dashboard exports its usage data as CSV

The daemon MUST expose `GET /api/stats/export`, which MUST return the usage data of the requested window and filters as a CSV file.

The endpoint MUST accept the same window and filter parameters as `GET /api/stats` — `window`, `from`, `to`, `project`, `provider` — and MUST resolve them exactly as that endpoint does, so that an export covers exactly the data the dashboard shows for that window. The endpoint MUST NOT accept a `group` parameter: the granularity of the export is stated by `by`.

The endpoint MUST accept a `by` parameter whose value is `bucket` or `session`, and MUST reject any other value — a missing one included — with `400`.

`by=bucket` MUST return one row per hour of the window that carries usage, in reverse chronological order — the most recent hour first. An hour whose input, output, cache creation and cache read counts are all zero MUST NOT have a row: the file is a table of usage, and a row of zeros carries no information. The hourly rows of the export, aggregated by their local day, MUST carry the same totals as the daily buckets the dashboard's trend chart renders for that window.

`by=session` MUST return one row per session of the window: the same sessions the dashboard's session table renders, in the same order.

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

#### Scenario: the hourly rows aggregate into the daily buckets of the chart
- **WHEN** a client requests `GET /api/stats/export?by=bucket&window=7d` and groups the file's rows by their local day
- **THEN** each day the file carries totals equal to the totals the dashboard's trend chart shows for that day, and a day the file does not carry is a day without usage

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
