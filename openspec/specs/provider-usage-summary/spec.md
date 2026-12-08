# provider-usage-summary Specification

## Purpose
TBD - created by archiving change provider-usage-summary. Update Purpose after archive.
## Requirements
### Requirement: the daemon serves a provider's usage summary over a read-only endpoint

The console MUST be able to read the usage summary of a single provider through a `GET` endpoint under `/api/providers/{name}/usage`, served by the same process that already serves the console and its other read-only endpoints.

The endpoint MUST answer with a document that carries the provider's name, the source of the data, the calendar dates the windows were derived from, and one entry per reported window.

The endpoint MUST reach the database without writing to it, and MUST NOT send any request to a network service: the usage data is already held locally, so reading it MUST NOT depend on any provider being reachable.

The endpoint MUST reject a provider name that is not a known provider of the installation with the same "provider does not exist" answer the other provider endpoints give, so that a name can never be used to reach a file outside the providers directory.

#### Scenario: the summary of a known provider is served
- **WHEN** the endpoint is asked for a provider that exists in the installation
- **THEN** it answers with the provider's name, the source, the dates the windows were derived from, and one entry per reported window

#### Scenario: reading the summary sends no network request
- **WHEN** the endpoint answers
- **THEN** it answers from the local telemetry database alone, without contacting any provider or any other network service

#### Scenario: an unknown provider is refused
- **WHEN** the endpoint is asked for a provider name that does not exist
- **THEN** it answers with the same "provider does not exist" answer the other provider endpoints give

### Requirement: the usage summary reports today, yesterday and the current week

The usage summary MUST report three windows for the requested provider: the current calendar day, the previous calendar day, and the current week.

The current week MUST start on the Monday of the calendar week that contains the current day, and MUST NOT be the same window as the trailing seven days the usage view offers: a day belongs to the current week when the day is on or after that Monday.

Every window MUST be derived from the clock of the server, in the time zone of the server, and the document MUST carry the calendar date the current day starts on and the calendar date the current week starts on, so that a consumer never has to derive those dates itself.

Every window MUST report the total tokens of that window as the sum of its input, output, cache read and cache creation tokens, and MUST report those four counts as well.

Every window MUST report the cache share of that window as the share of that window's total tokens that its cache read tokens and its cache creation tokens account for, and MUST report that share as a fraction between zero and one, and MUST report it as null when the total tokens of that window are zero, because a share of nothing is undefined rather than zero.

A window MUST count the tokens a session consumed inside that window, not only the tokens of the sessions that started inside it, so that tokens a long-running session consumes after midnight belong to the new day.

The document MUST carry the source of the data, so that a consumer can tell the summary counts the usage observed on this machine rather than the usage the provider's vendor billed for.

#### Scenario: the three windows are reported
- **WHEN** the summary of a provider is served
- **THEN** it carries an entry for the current day, an entry for the previous day and an entry for the current week

#### Scenario: the current week starts on the Monday of that week
- **WHEN** the summary is served on any day of a calendar week
- **THEN** the entry for the current week covers that Monday up to and including the current day, and the document carries the calendar date that Monday starts on

#### Scenario: the current week is not the trailing seven days
- **WHEN** the summary is served on a day that is not the last day of its calendar week
- **THEN** the entry for the current week covers fewer days than the trailing seven days the usage view offers, and the two windows are not interchangeable

#### Scenario: the dates are derived by the server
- **WHEN** the summary is served
- **THEN** the document carries the calendar date the current day starts on and the calendar date the current week starts on, computed in the time zone of the server

#### Scenario: the total is the sum of the four token counts
- **WHEN** the summary of a provider is served
- **THEN** the entry of every window carries the total tokens, and that value equals the input tokens plus the output tokens plus the cache read tokens plus the cache creation tokens of the same window

#### Scenario: the four token counts are carried as well
- **WHEN** the summary of a provider is served
- **THEN** the entry of every window carries the input tokens, the output tokens, the cache read tokens and the cache creation tokens of that window

#### Scenario: the cache share is carried
- **WHEN** the summary of a provider is served
- **THEN** the entry of every window carries the cache share of that window, and that share is the cache read tokens plus the cache creation tokens divided by the total tokens of the same window

#### Scenario: a window without tokens reports a null cache share
- **WHEN** the summary reports a window whose total tokens are zero
- **THEN** the cache share of that window is null rather than zero, because a share of nothing is undefined rather than zero

#### Scenario: tokens consumed after midnight belong to the new day
- **WHEN** a session that started before midnight consumes tokens after midnight
- **THEN** those tokens are counted in the window of the day they were consumed in, and not in the window of the day the session started in

#### Scenario: the source of the data is reported
- **WHEN** the summary of a provider is served
- **THEN** the document carries the source of the data, identifying it as the usage observed on this machine

### Requirement: the console shows the usage summary beside the quota of the selected provider

When the console shows the provider that is selected, it MUST show that provider's usage summary in a block placed to the right of the block that shows the provider's quota.

The two blocks MUST be laid out side by side, and the console MUST NOT promise that the two blocks stack on a narrow viewport: the console is a wide-screen surface, and the block that shows the quota needs the room its dimensions take.

The two blocks MUST share the available width evenly and MUST be stretched to a common height, so that they read as a pair rather than as two separate cards of different sizes left-aligned in the column.

The usage summary MUST be shown as a table that carries one row per reported window and one column per measure, and the columns MUST be the total tokens, the input tokens, the output tokens, the cache read tokens, the cache creation tokens and the cache share, in that order.

The rows of that table MUST be labelled with the current day, the previous day and the current week, in that order.

That table MUST have no outer frame: it MUST be drawn with the row separators of the console's tables and MUST NOT be drawn as a table with a frame around it, and MUST NOT be drawn with vertical separators between its columns.

The usage summary block MUST NOT carry a line of text in addition to that table, and in particular MUST NOT state where the numbers come from.

A window without any recorded usage MUST be shown with a placeholder in every cell of its row rather than with a zero, so that "nothing was recorded" is not read as "nothing was consumed".

The usage summary block MUST offer a refresh action in its title row, and the console MUST read the summary again when the user selects another provider.

A response that arrives after the user selected another provider MUST NOT be rendered for the provider that is no longer selected.

#### Scenario: the usage summary sits beside the quota
- **WHEN** the console shows the selected provider
- **THEN** the block that shows the quota and the block that shows the usage summary are laid out side by side

#### Scenario: the two blocks share the width and the height
- **WHEN** the console shows the quota block and the usage summary block side by side
- **THEN** the two blocks have the same width and the same height, whatever number of dimensions the quota block carries

#### Scenario: the summary is a table of windows and measures
- **WHEN** the usage summary block is rendered
- **THEN** it carries a table with one row per reported window and the columns total tokens, input tokens, output tokens, cache read tokens, cache creation tokens and cache share, in that order

#### Scenario: the rows are labelled by window
- **WHEN** the usage summary block is rendered
- **THEN** the rows of its table are labelled with the current day, the previous day and the current week, in that order

#### Scenario: the table has no outer frame
- **WHEN** the usage summary block is rendered
- **THEN** its table is drawn with row separators only, without a frame around it and without vertical separators between its columns

#### Scenario: the block carries no line of text besides the table
- **WHEN** the usage summary block is rendered
- **THEN** the block shows the table and nothing else, and in particular states nowhere where the numbers come from

#### Scenario: a window without usage is shown with placeholders
- **WHEN** the usage summary of a provider reports a window that holds no recorded usage
- **THEN** every cell of that row carries a placeholder rather than a zero

#### Scenario: the summary can be refreshed
- **WHEN** the usage summary block is rendered
- **THEN** it offers a refresh action in its title row that reads the summary again

#### Scenario: the summary follows the selected provider
- **WHEN** the user selects another provider
- **THEN** the console reads the usage summary of the provider that is now selected

#### Scenario: a late response is dropped
- **WHEN** the usage summary of the previously selected provider arrives after the user selected another provider
- **THEN** it is not rendered for the provider that is now selected

