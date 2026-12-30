# web-session-console Specification

## Purpose
TBD - created by archiving change web-session-console. Update Purpose after archive.

## Requirements

### Requirement: the console exposes a sessions view

`GET /ui` MUST serve a sessions view alongside the usage, providers and Claude views, switched by the same top navigation bar and the same hash-based routing.

The sessions view MUST consist of a left column listing the session projects and a right column listing the sessions of all projects.

Each project entry MUST report the project's working directory, its session count and its total size.

A project directory name MUST NOT be used as the source of the displayed working directory, because the encoding of that name is ambiguous.

#### Scenario: switching to the sessions view

- **WHEN** the user selects "sessions" in the top navigation bar
- **THEN** the page shows the project list in the left column and the session table in the right column, and the URL's fragment identifies the sessions view

#### Scenario: a project holding no session is still listed

- **WHEN** a directory under the projects directory holds no session file
- **THEN** the project list contains an entry for it, reporting zero sessions

#### Scenario: the working directory comes from the session record

- **WHEN** a project directory is named `-home-user-demo` and its sessions record the working directory `/home/user/demo`
- **THEN** the project entry displays `/home/user/demo`, not the directory name

#### Scenario: a project whose sessions disagree on the working directory

- **WHEN** the sessions of one project directory record two different working directories
- **THEN** the project entry displays the most frequent one and states how many distinct paths were found

### Requirement: the session index reports the stored sessions

`GET /api/sessions` MUST return every session file found under the projects directory.

Each entry MUST report the session id, the working directory it records, its title when one is available, its size in bytes, its last modification time, its start time and its token usage.

The response MUST use the field names `id`, `cwd`, `title`, `size`, `mod_time`, `start_time`, `project` and `usage`, and MUST report the modification time in RFC 3339 form. The `project` field MUST carry an opaque project identifier rather than the project directory name, because the directory name is the encoded absolute path and carries the user's name.

An entry MUST NOT carry any field other than `id`, `cwd`, `title`, `size`, `mod_time`, `start_time`, `project` and `usage`.

The `usage` field MUST be present on every entry. It MUST be `null` when no usage can be derived for the session, and otherwise an object reporting the session's token usage as described by the session usage requirement. The set of fields of an entry MUST NOT vary.

The `start_time` field MUST carry the timestamp of the first record of the session that carries a `timestamp` field, and MUST report it in RFC 3339 form. A session carrying no such record MUST report an empty `start_time` rather than omitting the field, so that the set of fields of an entry never varies.

The endpoint MUST return the entries ordered by last modification time, most recently modified first. A client MAY request another order with the `sort` parameter, whose value MUST be one of `mod_time`, `size` or `title`.

When the projects directory does not exist, the endpoint MUST return an empty list rather than an error, and MUST report that the projects directory is unavailable.

#### Scenario: the index reports each stored session

- **WHEN** the projects directory holds a session file `S.jsonl` of 100 bytes
- **THEN** the response contains an entry for `S` reporting its size as 100 bytes

#### Scenario: a session without a title is reported without one

- **WHEN** a session file carries no title record
- **THEN** its entry reports an empty title rather than omitting the field

#### Scenario: the start time is reported

- **WHEN** a session file's first records carry no timestamp and a later one does
- **THEN** its entry reports that record's timestamp as `start_time`, in RFC 3339 form

#### Scenario: a session without a timestamp is reported with an empty start time

- **WHEN** a session file carries no record with a timestamp
- **THEN** its entry reports an empty `start_time`, and the field is present

#### Scenario: a session without usage reports null usage

- **WHEN** a session file carries no `cost-state` record
- **THEN** its entry carries `usage: null`, and the `usage` field is present

#### Scenario: a session with usage reports it

- **WHEN** a session file carries a `cost-state` record
- **THEN** its entry carries a `usage` object with the session's token counts

#### Scenario: a missing projects directory is not an error

- **WHEN** the projects directory does not exist
- **THEN** the response holds an empty list and reports that the projects directory is unavailable

### Requirement: session metadata is extracted under a field allowlist

The indexer MUST read a session file to obtain metadata and usage, and MUST read no field outside an explicit allowlist.

The allowlist MUST consist of the top-level `cwd` field, the `aiTitle` field of a record whose type is `ai-title`, the `timestamp` field of the session's first record that carries one, and the `type`, `startTime` and `modelUsage` fields of a record whose type is `cost-state`, where only the `inputTokens`, `outputTokens`, `cacheReadInputTokens` and `cacheCreationInputTokens` counters of each model entry are read.

The `cwd` field MUST be read from a record of any type, because the first record carrying it is of type `attachment`.

The `timestamp` field MUST be read only from the first record that carries one, and MUST yield the session's start time; the indexer MUST stop looking for it once it is found.

The indexer MUST read a session file to its end, because `cost-state` records can appear at any position. Once the working directory, title and start time have been obtained, the indexer MUST NOT decode those fields from later records and MUST only decode records that can carry usage.

A value outside the allowlist MUST NOT be decoded into memory, in particular the `message` field of a record of type `user` or `assistant`, and the `lastPrompt` field of a record of type `last-prompt`.

The indexer MUST read a session file as a sequence of lines, and MUST decode only the lines that can carry an allowlisted field. A line that fails to decode MUST be skipped without discarding the fields already obtained.

#### Scenario: an allowed field is extracted

- **WHEN** a session file contains a record of type `ai-title` carrying `aiTitle`
- **THEN** the session's title is that value

#### Scenario: the start time is taken from the first record carrying one

- **WHEN** a session file's first records carry no timestamp and a later one does
- **THEN** the session's start time is that later record's timestamp

#### Scenario: the working directory is read from a record of any type

- **WHEN** the first record of a session file that carries `cwd` is of type `attachment`
- **THEN** the session's working directory is that record's `cwd` value

#### Scenario: a value outside the allowlist is never decoded

- **WHEN** a session file contains a record of type `user` carrying a `message`
- **THEN** the `message` value is not decoded into memory and the indexer moves on to the next line

#### Scenario: a malformed line does not discard the fields already obtained

- **WHEN** one line of a session file is not valid JSON and an earlier line carried `cwd`
- **THEN** the session's working directory is still reported

#### Scenario: usage is extracted from a cost-state record

- **WHEN** a session file contains a `cost-state` record carrying `startTime` and a `modelUsage` entry with token counters
- **THEN** the index reports the session's usage computed from those counters

#### Scenario: records after the title are still scanned for usage

- **WHEN** a session file's title record appears before its `cost-state` record
- **THEN** the session's usage is still reported

#### Scenario: usage fields on other record types are ignored

- **WHEN** a record whose type is not `cost-state` carries a `modelUsage` field
- **THEN** that field does not contribute to the reported usage

#### Scenario: a malformed cost-state line does not discard metadata

- **WHEN** a `cost-state` line is not valid JSON and an earlier line carried `cwd`
- **THEN** the session's working directory is still reported

### Requirement: the session index never exposes conversation content

The index and every session endpoint MUST NOT return, log or persist any conversation content.

The only values derived from a session file are the allowlisted metadata fields and the token usage counters derived from `cost-state` records.

#### Scenario: no conversation text reaches the response

- **WHEN** a client requests `GET /api/sessions`
- **THEN** no value in the response originates from a `user`, `assistant` or `last-prompt` record

### Requirement: the session index reports working directories in shortened form

Every working directory reported by a session endpoint MUST be presented in the shortened form that replaces the user's home directory prefix with `~`.

The full absolute working directory MUST NOT appear in a response, because the console is reachable from the local network.

#### Scenario: a working directory under the home directory is shortened

- **WHEN** a session records the working directory `/home/user/work/proj`
- **THEN** the response reports `~/work/proj`

#### Scenario: a working directory outside the home directory is reported unchanged

- **WHEN** a session records the working directory `/srv/proj`
- **THEN** the response reports `/srv/proj`

### Requirement: project directories are identified opaquely

A project MUST be identified to the client by an opaque identifier, and the project directory name MUST NOT appear in any response.

The identifier MUST be derived from the project directory name, so that the same project keeps the same identifier, and MUST NOT reveal the directory name.

A client MUST be able to delete a session, or a whole project, using that identifier; the server MUST resolve it to the project directory.

#### Scenario: the project field carries an identifier
- **WHEN** a client requests `GET /api/sessions`
- **THEN** each entry's `project` field carries an opaque identifier

#### Scenario: the directory name never reaches the client
- **WHEN** a client requests `GET /api/sessions`
- **THEN** no value in the response contains the project directory name

#### Scenario: an identifier resolves to its project
- **WHEN** a client deletes a session using the identifier reported for its project
- **THEN** the session of that project is the one that gets deleted

### Requirement: the trash reports shortened paths

Every path reported by the trash endpoint MUST be presented in the shortened form that replaces the user's home directory prefix with `~`.

The original path MUST remain recorded in the entry's metadata file, because restoring needs it, but MUST NOT appear in a response, because the console is reachable from the local network.

#### Scenario: the original path of a trash entry is shortened
- **WHEN** a client requests the trash listing after deleting a session under `/home/user/work/proj`
- **THEN** the listing reports `~/work/proj` and not the absolute path

#### Scenario: restoring needs no path from the client
- **WHEN** a client restores a trash entry
- **THEN** the daemon restores it from the path recorded in its metadata file, and the client supplies no path

### Requirement: the session index is cached and can be refreshed

The daemon MUST serve the session index from a cache rather than rescanning the projects directory on every request.

The cache MUST expire after a bounded interval. A client MUST be able to request an immediate rescan with the `refresh` parameter.

The cache MUST be invalidated when the modification time of the projects directory or of any project directory below it changes, because a session added to an existing project changes only that project's directory.

A deletion MUST invalidate the cache only after the deleted content has reached the trash, so that a failed deletion leaves the index unchanged.

#### Scenario: repeated requests do not rescan

- **WHEN** a client requests `GET /api/sessions` twice within the cache interval and no directory changed
- **THEN** the projects directory is scanned once

#### Scenario: a refresh forces a rescan

- **WHEN** a client requests `GET /api/sessions` with the refresh parameter
- **THEN** the daemon rescans the projects directory before responding

#### Scenario: a session added to an existing project appears

- **WHEN** a session file appears in a project directory that already existed
- **THEN** the next index request reports it

#### Scenario: a deletion invalidates the cache

- **WHEN** a client deletes a session and then requests `GET /api/sessions`
- **THEN** the deleted session is absent from the response

#### Scenario: a failed deletion leaves the index unchanged

- **WHEN** a deletion fails before its content reaches the trash
- **THEN** the session is still reported by the next index request

### Requirement: sessions can be deleted individually or by project

The console MUST allow a client to delete a single session by its project identifier and its id, and to delete every session of a project in one action.

Deleting a session MUST move its record file together with the companion directory that holds its sub-agent transcripts and its tool results.

The companion directory MUST be moved before the record file. When moving the companion directory fails, the operation MUST abandon the deletion and leave the session untouched.

Deleting a project MUST move every session record and every session's companion directory under it, and MUST remove the project directory itself once no session remains in it.

The response MUST report the number of deleted sessions and the number of bytes moved.

#### Scenario: a single session is deleted

- **WHEN** a client deletes the session `S` of the project `P`
- **THEN** the file `P/S.jsonl` and the companion directory `P/S/` no longer exist under the projects directory

#### Scenario: deleting a project removes its companion directories

- **WHEN** a client deletes a project directory that holds the session `S` and the companion directory `S/`
- **THEN** neither `S.jsonl` nor `S/` remains under that project directory

#### Scenario: deleting a project removes the project directory itself

- **WHEN** a client deletes a project directory whose sessions have all been removed
- **THEN** the project directory no longer exists under the projects directory

#### Scenario: a failed move leaves the session in place

- **WHEN** moving the companion directory of a session fails
- **THEN** the session's record file and companion directory are both still present

### Requirement: sessions older than a threshold can be deleted in bulk

The console MUST allow a client to delete every session whose last modification time is older than a given number of days.

The number of days MUST be at least `1` and MUST NOT exceed `3650`; a request with a value outside that range MUST be rejected without deleting anything. The upper bound exists so that a single request cannot remove every session stored on the machine.

The endpoint MUST attempt every qualifying session and MUST report both the number of sessions that reached the trash and the number that did not, so that a partial failure is visible.

#### Scenario: only old sessions are deleted

- **WHEN** a client requests the deletion of sessions older than 7 days and three of the ten sessions qualify
- **THEN** those three sessions are moved to the trash and the other seven remain

#### Scenario: a threshold below one day is rejected

- **WHEN** a client requests the deletion of sessions older than 0 days
- **THEN** the response status is `400` and no session is deleted

#### Scenario: a threshold above the maximum is rejected

- **WHEN** a client requests the deletion of sessions older than 100000 days
- **THEN** the response status is `400` and no session is deleted

#### Scenario: the outcome is reported

- **WHEN** a client requests the deletion of sessions older than 30 days
- **THEN** the response reports the number of deleted sessions and the number of bytes moved

### Requirement: deletion moves the target into the trash

A deletion MUST NOT discard a session's bytes outright. It MUST move them into the launcher's trash directory, from where they can be restored.

Each trash entry MUST be a directory holding the moved content under a fixed layout — the session record as `payload/session.jsonl` and the companion directory as `payload/companion/` — and a `meta.json` file recording the entry's kind, the original absolute path, the session id, the original modification time and the byte count.

The `meta.json` file MUST be written only after the moved content is in place, so that an entry without a `meta.json` is an incomplete move. The daemon MUST treat an entry without a `meta.json` as invalid and MUST NOT restore it.

Moving MUST place the content under the launcher's own trash directory, MUST NOT be implemented as a copy that leaves the original in place, and MUST succeed when the trash directory and the projects directory are on different filesystems.

When the move cannot be performed as a rename, the daemon MUST copy the content first, flush it, and only then remove the original, so that an interrupted move leaves the original in place rather than losing it.

#### Scenario: the session leaves the projects directory

- **WHEN** a client deletes the session `S`
- **THEN** the file `S.jsonl` no longer exists under the projects directory and its content exists in a trash entry

#### Scenario: the original path is recorded

- **WHEN** a client deletes the session `S` of the project directory `P`
- **THEN** the trash entry's `meta.json` records `S`'s original path under `P`

#### Scenario: the move succeeds across filesystems

- **WHEN** the trash directory and the projects directory are on different filesystems
- **THEN** the deletion still completes and the content exists only in the trash

#### Scenario: an interrupted move leaves the original in place

- **WHEN** the move of a session is interrupted after its content was copied but before the original was removed
- **THEN** the session's record file still exists under the projects directory

#### Scenario: an entry without a meta file is not restorable

- **WHEN** a trash entry holds content but no `meta.json`
- **THEN** the daemon does not restore it

### Requirement: the trash retains deleted sessions and can restore them

The console MUST list the entries of the trash, reporting what each entry holds and how much space it occupies.

The console MUST allow a client to restore a trash entry, which MUST put the content back at the path recorded in its `meta.json`.

Restoring MUST place the session record and its companion directory back under the recorded path, and MUST fail without writing anything when that path is already occupied.

#### Scenario: the trash is listed

- **WHEN** a client requests the trash listing after one deletion
- **THEN** the listing contains one entry reporting the deleted session

#### Scenario: a trash entry is restored

- **WHEN** a client restores a trash entry whose recorded path is `P/S.jsonl`
- **THEN** the file exists again at `P/S.jsonl` and the companion directory exists again at `P/S/`

#### Scenario: restoring onto an occupied path fails

- **WHEN** a client restores a trash entry whose recorded path is already occupied
- **THEN** the response reports the conflict and the existing content is left untouched

### Requirement: the trash is emptied on a retention schedule

The daemon MUST remove trash entries that are older than a retention period, and MUST do so on a schedule rather than waiting for a request.

The retention period MUST be configurable and MUST default to seven days.

Trash pruning MUST NOT prevent the daemon from starting or serving requests when it fails.

#### Scenario: an expired entry is removed

- **WHEN** the daemon prunes the trash and an entry is older than the retention period
- **THEN** that entry no longer exists in the trash directory

#### Scenario: a failed prune does not stop the daemon

- **WHEN** pruning the trash fails
- **THEN** the daemon keeps serving requests and reports the failure in its log

### Requirement: the trash is not readable by other users of the machine

The trash directory MUST be created with permissions that restrict it to the owning user, and the metadata file of a trash entry MUST be readable by the owning user only.

The content moved into the trash MUST keep the permissions it had in the projects directory.

#### Scenario: the trash directory is private

- **WHEN** the daemon creates the trash directory
- **THEN** the directory is not readable by other users of the machine

### Requirement: session file paths are never supplied by the client

No session endpoint MUST accept a filesystem path from the client.

A client MUST identify a session by its project identifier and its id. The server MUST resolve the identifier to its project directory, compose the path from the resolved directory, the session id and the configured projects directory, and MUST reject a request whose composed path would lie outside that directory.

A project identifier that is not of the expected opaque form, and a session id that contains a path separator, a parent-directory reference, a volume name or an absolute path prefix, MUST be rejected without touching the filesystem.

A project directory that is not a real directory MUST be rejected without touching the filesystem.

Restoring a trash entry MUST place its content at the path recorded in its `meta.json`, and MUST verify before writing that the recorded path lies inside the projects directory. A recorded path outside it MUST be refused and MUST be reported in the log.

#### Scenario: a traversal attempt is rejected

- **WHEN** a client requests the deletion of the session `..%2F..%2Fetc%2Fpasswd` with a JSON content type
- **THEN** the response status is `404` and no file outside the projects directory is touched

#### Scenario: a directory name with a separator is rejected

- **WHEN** a client requests the deletion of the project `foo%2Fbar`
- **THEN** the response status is `404`

#### Scenario: a project directory that is a link is rejected

- **WHEN** the project directory is a symbolic link pointing outside the projects directory
- **THEN** the response status is `404` and the link's target is not touched

#### Scenario: restoring to a path outside the projects directory is refused

- **WHEN** a trash entry records an original path outside the projects directory
- **THEN** the restore is refused, nothing is written, and the refusal is reported in the log

### Requirement: the bulk deletion can be previewed without deleting anything

The console MUST allow a client to request a preview of the bulk deletion, which MUST report what that deletion would remove without removing it.

A preview MUST derive the qualifying sessions from the same computation the deletion itself uses, so that the reported set and the deleted set come from one set of rules rather than from two.

A preview MUST NOT move any content into the trash, MUST NOT remove any file, and MUST NOT alter the daemon's session index.

The preview MUST report the number of sessions that would reach the trash, the number of bytes that would be moved, and the number of sessions that could not be resolved. It MUST list the qualifying sessions with their working directory, their title, their size and their last modification time.

The working directory of a listed session MUST be presented in the shortened form that every session endpoint uses, and the project MUST be identified by its opaque identifier rather than by its directory name.

#### Scenario: a preview reports what would be deleted

- **WHEN** a client requests a preview for sessions older than 7 days and three of the ten sessions qualify
- **THEN** the response reports three sessions with their sizes, and no session has been moved to the trash

#### Scenario: a preview removes nothing

- **WHEN** a client requests a preview and then requests the session listing
- **THEN** every session is still reported

#### Scenario: a preview and a deletion agree

- **WHEN** a client requests a preview and then requests the deletion with the same number of days, and nothing has changed in between
- **THEN** the sessions reported by the preview are the sessions that reach the trash

#### Scenario: a preview lists a session without disclosing its project directory

- **WHEN** a client requests a preview and the response holds a session of a project
- **THEN** the response carries an opaque project identifier and no project directory name

### Requirement: the sessions view shortens long working directories from the start

In the project list, the session table's project column, and the selected-project heading, a working directory that does not fit MUST be shortened from the start, keeping its last segment and the separator style of the original path. A backslash-separated Windows path MUST be split and rejoined with `\` and prefixed with `...\`; a slash-separated path MUST keep `.../` and `/`. A path that fits MUST be displayed unchanged, and the full path MUST remain available as a hover title.

#### Scenario: a slash-separated path is shortened from the start

- **WHEN** a working directory such as `~/workspace/golang/daily-report-notice` does not fit the available width
- **THEN** it is displayed as `.../` followed by trailing segments, with the last segment preserved

#### Scenario: a backslash-separated Windows path is shortened from the start

- **WHEN** a working directory such as `D:\WuhuTech\A2026HangYeDaShi\branch_zhong_hai_you\spark_industry_master` does not fit the available width
- **THEN** it is shortened to `...\` followed by trailing backslash-separated segments, the last segment is preserved, and no `/` appears in the displayed value

#### Scenario: both the project list and the session table apply the same rule

- **WHEN** a project records a long Windows working directory
- **THEN** the project list entry and the project column of the session table both display the shortened backslash-styled value, and selecting the project shows the same style in the heading

#### Scenario: a working directory that fits is displayed unchanged

- **WHEN** a working directory fits the available width
- **THEN** it is displayed exactly as reported, including its original separators

### Requirement: the session index reports each session's token usage

The token usage of a session MUST be derived only from the `cost-state` records of its session file. For each record, the indexer MUST sum `inputTokens`, `outputTokens`, `cacheReadInputTokens` and `cacheCreationInputTokens` across all `modelUsage` entries. Usage MUST NOT be derived from the `usage` field of assistant message records.

#### Scenario: usage is summed across models

- **WHEN** a `cost-state` record's `modelUsage` holds two models with token counters
- **THEN** the reported counts are the sums of both models

#### Scenario: a session without a cost-state record has no usage

- **WHEN** a session file carries assistant message records with a `usage` field but no `cost-state` record
- **THEN** its entry reports `usage: null`

### Requirement: usage aggregates cost-state segments by start time

`cost-state` records sharing the same `startTime` MUST be treated as snapshots of one segment and MUST count once, using the last snapshot in file order. Records with different `startTime` values MUST be summed as separate segments. A session with no `cost-state` record MUST report `usage: null`.

#### Scenario: segments with different start times are summed

- **WHEN** a session file carries `cost-state` records with two distinct `startTime` values
- **THEN** the reported counts are the sum of both segments

#### Scenario: repeated snapshots of one segment count once

- **WHEN** a session file carries two `cost-state` records with the same `startTime`, the later carrying higher counters
- **THEN** the reported counts equal the later snapshot's counters, not their sum

### Requirement: usage is reported with total tokens and cache ratio

The reported usage MUST be an object carrying the fields `total`, `input`, `output`, `cache_read`, `cache_creation` and `cache_ratio`.

`total` MUST equal the sum of `input`, `output`, `cache_read` and `cache_creation`.

`cache_ratio` MUST equal `(cache_read + cache_creation) / total`, and MUST be `null` when `total` is zero.

A session whose `cost-state` records all carry zero counters MUST report a usage object with zero counts and `cache_ratio: null`, rather than `null` usage.

#### Scenario: cache ratio is computed from cached tokens

- **WHEN** a session reports `input` 100, `output` 200, `cache_read` 600 and `cache_creation` 100
- **THEN** `total` is 1000 and `cache_ratio` is 0.7

#### Scenario: zero total leaves the cache ratio undefined

- **WHEN** a session reports zero counts across all four token classes
- **THEN** `total` is 0 and `cache_ratio` is `null`

### Requirement: the sessions view shows a usage column

The session table MUST include a usage column, both in the all-projects view and in the single-project view.

The usage cell MUST show the session's total token count in compact form followed by its cache ratio in parentheses, using the same formatting rules as the usage view. It MUST show `—` when the session has no usage or its total token count is zero.

#### Scenario: the all-projects view shows the usage column

- **WHEN** the user opens the sessions view with no project selected
- **THEN** the session table header contains a usage column

#### Scenario: the single-project view shows the usage column

- **WHEN** the user selects a project in the sessions view
- **THEN** the session table header contains a usage column

#### Scenario: usage is displayed as tokens with the cache ratio

- **WHEN** a session reports `total` 83656086 and `cache_ratio` 0.9879
- **THEN** its usage cell displays `83.7M (98.8%)`

#### Scenario: missing or zero usage shows a placeholder

- **WHEN** a session reports `usage: null` or a usage with `total` 0
- **THEN** its usage cell displays `—`

### Requirement: the sessions view offers a per-row delete action

The session table MUST include an action column with a delete button on each session row, in both the all-projects and single-project views. Activating the button MUST ask for confirmation; confirming MUST delete that single session through the existing single-session delete endpoint (moving it to the trash) and refresh the session list and the trash. Cancelling MUST NOT delete anything. The existing multi-selection, threshold and whole-project deletions MUST remain available.

#### Scenario: the all-projects view shows the action column

- **WHEN** the user opens the sessions view with no project selected
- **THEN** the session table header contains an action column

#### Scenario: the single-project view shows the action column

- **WHEN** the user selects a project in the sessions view
- **THEN** the session table header contains an action column

#### Scenario: confirming the row delete moves the session to the trash

- **WHEN** the user clicks the delete button of a session row and confirms
- **THEN** the session is moved into the trash and the session list and the trash are refreshed

#### Scenario: cancelling the row delete leaves the session in place

- **WHEN** the user clicks the delete button of a session row and cancels the confirmation
- **THEN** the session remains in the list and no delete request is sent

### Requirement: a row deletion reports its outcome

After a successful deletion the view MUST report the outcome in the status line. When the session is already gone, the view MUST report that rather than claiming success.

#### Scenario: deleting a session that is already gone is reported

- **WHEN** the user confirms deletion of a session that no longer exists
- **THEN** the view reports that the session is already gone instead of reporting success
