## MODIFIED Requirements

### Requirement: the dashboard supports window switching, filtering and refresh
The dashboard MUST let the user change the time window, filter by project, by provider and by model, and refresh manually.

The dashboard MUST NOT poll for data on a timer. A data request MUST be issued when the user changes the window, applies a filter, clicks the refresh button, or brings the usage view back into view. When a filter or window changes, any in-flight data request MUST be cancelled so that a stale response cannot overwrite the newly selected view.

Each filter input MUST be clearable. A control MUST be offered that empties the input, drops that filter from the next request, and re-renders the view; the control MUST be absent while the input holds no value.

The filter inputs MUST divide the space left on the filter row between them, so that a long project, provider or model name fits without the page being widened.

The refresh button MUST report the generation time of the data it currently displays, without adding a separate element to the page's layout.

#### Scenario: changing the window reloads the data
- **WHEN** the user selects the `30d` window in the dashboard
- **THEN** the page re-requests the data with `window=30d` and re-renders the charts, the cards and the table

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
