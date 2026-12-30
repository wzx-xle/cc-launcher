# provider-archive Specification

## Purpose
Lets a user move a provider that is no longer in use into an archive subdirectory of the providers directory, where its configuration is preserved but hidden from selection, quota refresh and launch, and can be restored later.

## Requirements

### Requirement: archived providers live in an archived subdirectory

Archiving a provider MUST move `~/.cc-launcher/providers/<name>.json` to `~/.cc-launcher/providers/archived/<name>.json`; restoring MUST move it back. Both operations MUST preserve the file's bytes and MUST be a move rather than a copy. The archived path MUST be validated to lie inside the archived directory.

#### Scenario: archiving moves the file into the archive

- **WHEN** a provider `foo` is active and is archived
- **THEN** `providers/foo.json` no longer exists and `providers/archived/foo.json` exists with the same bytes

#### Scenario: restoring moves the file back

- **WHEN** a provider `foo` is archived and is restored
- **THEN** `providers/archived/foo.json` no longer exists and `providers/foo.json` exists with the same bytes

#### Scenario: an archived path outside the archive is rejected

- **WHEN** a request names a provider whose name would resolve outside the archived directory
- **THEN** the operation is refused without touching the filesystem

#### Scenario: a missing archive directory is treated as empty

- **WHEN** the archive directory does not exist yet and the providers are listed with archived entries included
- **THEN** the archived set is empty and listing succeeds

### Requirement: archive and restore never overwrite an existing file

Archiving MUST fail when the archive already holds that name, and restoring MUST fail when the active directory already holds that name. A failed archive or restore MUST leave both files unchanged. Archiving a name that is not an active provider, or restoring a name that is not archived, MUST be refused.

#### Scenario: archiving does not overwrite an archived file

- **WHEN** the archive already holds `foo.json` and an active `foo` is archived
- **THEN** the operation is refused and the archived file is unchanged

#### Scenario: restoring does not overwrite an active file

- **WHEN** the active directory already holds `foo.json` and an archived `foo` is restored
- **THEN** the operation is refused and the active file is unchanged

#### Scenario: archiving an unknown provider is refused

- **WHEN** a client tries to archive a name that is not an active provider
- **THEN** the operation is refused and no file is moved

#### Scenario: restoring a provider that is not archived is refused

- **WHEN** a client tries to restore a name that is active or unknown
- **THEN** the operation is refused and no file is moved

### Requirement: provider names are unique across active and archived locations

A provider name MUST be unique across the active providers directory and the archive. Creating or copying a provider MUST be rejected when the name is used in either location.

#### Scenario: creating a provider with an archived name is rejected

- **WHEN** a provider named `foo` exists only in the archive and a client tries to create or copy a provider named `foo`
- **THEN** the operation is rejected and neither file is created

#### Scenario: an active file shadows an archived file with the same name

- **WHEN** both `providers/foo.json` and `providers/archived/foo.json` exist (for example from a manual copy)
- **THEN** resolving `foo` addresses the active file, and listing all providers reports only the active `foo` entry

### Requirement: archived providers are hidden from selection

Archived providers MUST NOT appear in any provider selection list: the TUI provider stage and `ccl provider --list`. Resolving a provider by name for launching, switching or validating through the CLI MUST treat an archived provider as nonexistent. Archiving MUST NOT rewrite the recorded active provider or directory bindings; a pre-selection naming an archived provider MUST match no row, and when no active provider exists the TUI MUST report that there is no selectable provider.

#### Scenario: the TUI selection list omits archived providers

- **WHEN** the providers directory holds active `alpha` and archived `beta`
- **THEN** the TUI provider list shows `alpha` and does not show `beta`

#### Scenario: the CLI provider list omits archived providers

- **WHEN** the providers directory holds active `alpha` and archived `beta` and the user runs `ccl provider --list`
- **THEN** the output lists `alpha` and does not list `beta`

#### Scenario: switching to an archived provider is rejected as unknown

- **WHEN** the user runs `ccl provider beta` for an archived provider `beta`
- **THEN** the command fails reporting that `beta` does not exist

#### Scenario: a pre-selection naming an archived provider matches no row

- **WHEN** the recorded active provider is archived and the TUI opens
- **THEN** no row carries the pre-selected marker and the first active provider is at the cursor

#### Scenario: no active provider is reported as unselectable

- **WHEN** every provider is archived and the TUI starts
- **THEN** it reports that there is no selectable provider instead of offering an empty list

### Requirement: archived providers are excluded from quota refresh and activation

The periodic quota refresh MUST NOT query an archived provider, and an activation declaration naming an archived provider MUST be rejected. Quota data entries of archived providers MUST be kept: pruning quota entries MUST treat archived providers as live, so that archiving or deleting another provider MUST NOT remove an archived provider's quota entry. Deleting an archived provider MUST remove its quota entry.

#### Scenario: the daemon refresh ignores archived providers

- **WHEN** a provider with a quota interface is archived and the daemon runs a refresh cycle
- **THEN** the daemon sends no quota request for that provider

#### Scenario: an activation declaration for an archived provider is rejected

- **WHEN** a client declares an archived provider name to the daemon as active
- **THEN** the daemon rejects the declaration and queries no quota interface

#### Scenario: pruning keeps archived providers' quota entries

- **WHEN** an active provider is deleted while another provider is archived and has a quota entry
- **THEN** the archived provider's quota entry remains in the quota data file

#### Scenario: a daemon refresh cycle keeps archived providers' quota entries

- **WHEN** the daemon completes a periodic quota refresh while a provider is archived and has a quota entry
- **THEN** the archived provider's quota entry remains in the quota data file and no quota request is sent for it

#### Scenario: deleting an archived provider removes its quota entry

- **WHEN** an archived provider that has a quota entry is deleted
- **THEN** its configuration file is gone and its quota entry is removed from the quota data file
