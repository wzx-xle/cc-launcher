## MODIFIED Requirements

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
