## MODIFIED Requirements

### Requirement: the dashboard is a four-view console with a top navigation bar

`GET /ui` MUST serve a single self-contained page that presents four views — usage, providers, Claude and sessions — switched by a top navigation bar.

The page MUST use hash-based routing, so that a browser reload never depends on server-side route fallback.

Each view MUST consist of a left column holding a list of objects and a right column holding that object's detail or editor. The usage view's left column MUST be empty and its right column MUST hold the existing usage dashboard, whose rendering behavior MUST be unchanged by the restructuring.

The sessions view MUST hold a list of session projects in its left column and the sessions of all projects in its right column.

The console's scripts and stylesheets MUST be embedded in the binary and MUST NOT be fetched from the internet. The console MUST NOT introduce a front-end build step: its assets MUST be plain files embedded with `go:embed`.
The top bar MUST report the version of the binary that serves the page, as a `Version: <version>` label placed before the theme toggle. The version MUST be the one injected into that binary at build time; the page MUST NOT report a version of its own, because the daemon serving the console is frequently older than the launcher the user just upgraded, and the label is what tells the two apart. A build with no version injected MUST report `dev`.

#### Scenario: switching views changes the visible content

- **WHEN** the user selects "providers" in the top navigation bar
- **THEN** the page shows the provider list in the left column and the provider's detail in the right column, and the URL's fragment identifies the providers view

#### Scenario: the usage view still renders the existing dashboard

- **WHEN** the user selects "usage" in the top navigation bar
- **THEN** the page shows the KPI cards, the trend chart, the share breakdowns and the session table exactly as before, and the left column is empty

#### Scenario: switching to the sessions view

- **WHEN** the user selects "sessions" in the top navigation bar
- **THEN** the page shows the project list in the left column and the session table in the right column, and the URL's fragment identifies the sessions view

#### Scenario: the console needs no external asset

- **WHEN** a client loads the console with no outbound network access
- **THEN** the page renders fully, with every script and stylesheet served by the daemon


#### Scenario: the top bar reports the serving binary's version
- **WHEN** a client loads the console
- **THEN** the top bar shows a `Version: <version>` label ahead of the theme toggle, carrying the version injected into the binary that served the page
