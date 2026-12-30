# Spec Delta

## MODIFIED Requirements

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

## ADDED Requirements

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
