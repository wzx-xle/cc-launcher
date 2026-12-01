## MODIFIED Requirements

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

## ADDED Requirements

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
