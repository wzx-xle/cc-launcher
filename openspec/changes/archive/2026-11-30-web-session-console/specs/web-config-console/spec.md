## RENAMED Requirements

- FROM: `### Requirement: the dashboard is a three-view console with a top navigation bar`
- TO: `### Requirement: the dashboard is a four-view console with a top navigation bar`

## MODIFIED Requirements

### Requirement: the dashboard is a four-view console with a top navigation bar

`GET /ui` MUST serve a single self-contained page that presents four views — usage, providers, Claude and sessions — switched by a top navigation bar.

The page MUST use hash-based routing, so that a browser reload never depends on server-side route fallback.

Each view MUST consist of a left column holding a list of objects and a right column holding that object's detail or editor. The usage view's left column MUST be empty and its right column MUST hold the existing usage dashboard, whose rendering behavior MUST be unchanged by the restructuring.

The sessions view MUST hold a list of session projects in its left column and the sessions of all projects in its right column.

The console's scripts and stylesheets MUST be embedded in the binary and MUST NOT be fetched from the internet. The console MUST NOT introduce a front-end build step: its assets MUST be plain files embedded with `go:embed`.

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

### Requirement: the user-level Claude configuration files can be edited

The console MUST expose exactly two editable Claude configuration files: `~/.claude/settings.json` and `~/.claude/CLAUDE.md`.

`GET /api/claude/files` MUST return the identifiers and metadata of those files. Each returned `path` MUST be expressed in tilde form — the user's home directory prefix replaced by `~` — and MUST NOT contain the absolute home directory path. The tilde form MUST keep the platform's own path separator, so a Windows home directory of `C:\Users\me` yields `~\.claude\settings.json` rather than a slash-normalized path.

`GET /api/claude/file/{id}` MUST return the file's text and an entity tag derived from its content.

`PUT /api/claude/file/{id}` MUST replace the file's content. It MUST require an `If-Match` header carrying the entity tag returned by the read, MUST respond `409` when the tag does not match, MUST validate `settings.json` against the known-key schema and respond `400` when validation fails, MUST back up the previous content, and MUST write atomically.

The console MUST NOT expose `~/.claude.json`, any project-level configuration file, or any file outside the two listed above **as an editable configuration file**. The sessions view MAY list and delete the session records under `~/.claude/projects/`, which are session transcripts rather than configuration, and MUST NOT offer to edit their content.

Reading and writing those files MUST continue to use the real absolute path; the tilde form is a presentation of the path, not its replacement.

#### Scenario: the file list reports the two editable files

- **WHEN** a client requests `GET /api/claude/files`
- **THEN** the response holds exactly two entries, for `settings.json` and `CLAUDE.md`

#### Scenario: the file list reports tilde-form paths

- **WHEN** a client requests `GET /api/claude/files`
- **THEN** each entry's `path` begins with `~` and does not contain the user's home directory path

#### Scenario: the tilde form keeps the platform's path separator

- **WHEN** a client requests `GET /api/claude/files` on a host whose home directory is `C:\Users\me`
- **THEN** the reported path for the settings file is `~\.claude\settings.json`

#### Scenario: saving a settings file with a stale tag is rejected

- **WHEN** a client PUTs `settings.json` with an `If-Match` tag that no longer matches the file's content
- **THEN** the response status is `409` and the file's content is unchanged

#### Scenario: an invalid settings file is rejected before writing

- **WHEN** a client PUTs a `settings.json` whose known key has the wrong type
- **THEN** the response status is `400` and the file's content is unchanged

#### Scenario: saving a markdown file backs up the previous content

- **WHEN** a client successfully saves `CLAUDE.md`
- **THEN** a copy of the previous content exists in the backup directory

#### Scenario: an unknown file identifier is rejected

- **WHEN** a client requests `GET /api/claude/file/anything-else`
- **THEN** the response status is `404`

#### Scenario: session records are not editable configuration

- **WHEN** a client lists the sessions view
- **THEN** the console offers no editor for a session record's content

### Requirement: write operations are confined to a path allowlist

No endpoint MUST write to a location derived from a client-supplied path.

A provider name MUST match `^[A-Za-z0-9._-]{1,64}$` and MUST NOT contain a path separator or a parent-directory reference. The provider's file path MUST be composed from the providers directory and that name, and MUST be verified to lie inside the providers directory.

The Claude file endpoints MUST accept only the two known identifiers and MUST map them to fixed paths.

The session endpoints MUST compose every path from the configured projects directory and an opaque project identifier or session id supplied by the client, and MUST verify that the composed path lies inside the projects directory. A client MUST NOT be able to name a location outside the projects directory.

The session endpoints MUST NOT accept a project directory name from the client, because that name is the encoded absolute path and carries the user's name; the identifier MUST be resolved to the directory by the server.

A request naming anything else MUST be rejected without touching the filesystem.

#### Scenario: a traversal attempt is rejected

- **WHEN** a client requests `GET /api/providers/..%2F..%2Fetc%2Fpasswd`
- **THEN** the response status is `404` and no file outside the providers directory is read

#### Scenario: a provider name with a separator is rejected

- **WHEN** a client requests `GET /api/providers/foo%2Fbar`
- **THEN** the response status is `404`

#### Scenario: a session traversal attempt is rejected

- **WHEN** a client requests the deletion of the session `..%2F..%2Fetc%2Fpasswd` with a JSON content type
- **THEN** the response status is `404` and no file outside the projects directory is touched

### Requirement: writes are backed up before they are applied

Every write to a configuration file MUST copy the file's current content into the backup directory before the new content is written, and the backup MUST be kept under the launcher's own backup directory.

Backups MUST be retained for a bounded number of versions per file, older ones being removed, so that the backup directory does not grow without bound.

Deleting a session MUST NOT discard its bytes. The deleted content MUST be moved into the launcher's own trash directory, from where it can be restored, and MUST be retained there until the trash's retention period expires.

#### Scenario: every write leaves a backup

- **WHEN** a client successfully writes any editable configuration file
- **THEN** a copy of that file's content before the write exists in the backup directory

#### Scenario: old backups are pruned

- **WHEN** more backups exist for a file than the retention limit
- **THEN** the oldest backups for that file are removed and the newest are kept

#### Scenario: a deleted session is retained in the trash

- **WHEN** a client deletes a session
- **THEN** the session's content exists in the launcher's trash directory and is still recoverable
