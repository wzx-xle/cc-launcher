## MODIFIED Requirements

### Requirement: the session index reports the stored sessions

`GET /api/sessions` MUST return every session file found under the projects directory.

Each entry MUST report the session id, the working directory it records, its title when one is available, its size in bytes, its last modification time and its start time.

The response MUST use the field names `id`, `cwd`, `title`, `size`, `mod_time`, `start_time` and `project`, and MUST report the modification time in RFC 3339 form. The `project` field MUST carry an opaque project identifier rather than the project directory name, because the directory name is the encoded absolute path and carries the user's name.

An entry MUST NOT carry any field other than `id`, `cwd`, `title`, `size`, `mod_time`, `start_time` and `project`.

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

#### Scenario: a missing projects directory is not an error

- **WHEN** the projects directory does not exist
- **THEN** the response holds an empty list and reports that the projects directory is unavailable
