# Spec Delta

## MODIFIED Requirements

### Requirement: providers can be listed and read

`GET /api/providers` MUST return the configured active providers, each entry carrying the provider name, its `order` and `note` metadata when present, whether it declares a quota interface, whether it carries a credential, and an `archived` flag that is `false` for active providers. With the query parameter `include_archived=1` the response MUST also include archived providers, each with `archived: true`, with active entries before archived entries and each group sorted by `(order asc, name asc)`.

`GET /api/providers/{name}` MUST return the provider's configuration file as raw JSON text together with an entity tag derived from that file's content and its location (active or archived), resolving the name in the active directory or, when not active, in the archive. The endpoint MUST return the file's bytes as stored and MUST NOT re-serialize or reorder them.

#### Scenario: the provider list reports the display metadata

- **WHEN** a client requests `GET /api/providers` and three providers are configured, one of them with a `note`
- **THEN** the response holds three entries, and the entry for the annotated provider carries the note

#### Scenario: the default list omits archived providers

- **WHEN** a client requests `GET /api/providers` without `include_archived` and one provider is archived while another is active
- **THEN** the response holds only the active entry, with `archived: false`

#### Scenario: reading a provider returns its raw file and a tag

- **WHEN** a client requests `GET /api/providers/iflytek` and the provider's file contains a specific JSON document
- **THEN** the response body carries that JSON document's text and an entity tag that changes when the file's content changes

#### Scenario: an unknown provider is rejected

- **WHEN** a client requests `GET /api/providers/does-not-exist`
- **THEN** the response status is `404`

#### Scenario: archived providers are listed after active providers with the flag

- **WHEN** a client requests `GET /api/providers?include_archived=1` and one provider is archived while another is active
- **THEN** the archived entry carries `archived: true`, the active entry carries `archived: false`, and the active entry comes first

#### Scenario: reading an archived provider returns its archived file

- **WHEN** a client requests `GET /api/providers/old` and `old` exists only in the archive
- **THEN** the response carries the archived file's bytes and an entity tag derived from them

### Requirement: providers can be created, copied and deleted

`POST /api/providers` MUST create an active provider. The request body MUST carry either a template name — resolved with the same template catalogue the CLI uses — or the full configuration text together with a name. The endpoint MUST reject a name that already exists in the active directory or in the archive, and MUST reject a name that is not a valid file name.

`POST /api/providers/{name}/copy` MUST create an active provider holding a copy of the named provider's configuration, under the name given in the request body; the source name MUST resolve in either the active directory or the archive, and the new name MUST NOT exist in either location.

`DELETE /api/providers/{name}` MUST remove the provider's configuration file — resolving the name in the active directory or the archive — and MUST also remove that provider's quota entry from the quota data file, so that a deleted provider does not keep showing a quota.

Pruning quota entries MUST treat archived providers as live, so that deleting one provider MUST NOT remove the quota entry of an archived provider.

The delete endpoint MUST NOT remove a provider's quota entry when the provider does not exist.

#### Scenario: creating a provider from a template

- **WHEN** a client POSTs `{"template": "deepseek", "name": "my-deepseek"}` and no provider by that name exists
- **THEN** the response status is `200` and a provider configuration file for `my-deepseek` exists

#### Scenario: creating a provider with an existing name is rejected

- **WHEN** a client POSTs a creation request whose name matches an existing provider
- **THEN** the response status is `409` and the existing provider's file is unchanged

#### Scenario: creating a provider with an archived name is rejected

- **WHEN** a client POSTs a creation request whose name matches a provider that exists only in the archive
- **THEN** the response status is `409` and the archived provider's file is unchanged

#### Scenario: copying a provider

- **WHEN** a client POSTs `{"name": "copy-of-it"}` to `/api/providers/iflytek/copy`
- **THEN** the new provider's configuration equals the source provider's configuration

#### Scenario: copying an archived provider

- **WHEN** a client POSTs `{"name": "old-copy"}` to `/api/providers/old/copy` and `old` is archived
- **THEN** the new active provider `old-copy` holds a copy of the archived provider's configuration

#### Scenario: deleting a provider removes its quota entry

- **WHEN** a client deletes a provider that has an entry in the quota data file
- **THEN** the provider's configuration file is gone and the quota data file no longer holds an entry for that provider

#### Scenario: deleting an archived provider removes its quota entry

- **WHEN** a client deletes an archived provider that has an entry in the quota data file
- **THEN** the archived configuration file is gone and the quota data file no longer holds an entry for that provider

#### Scenario: deleting an active provider keeps archived providers' quota entries

- **WHEN** a client deletes an active provider while an archived provider holds an entry in the quota data file
- **THEN** the archived provider's quota entry remains in the quota data file

## ADDED Requirements

### Requirement: providers can be archived and restored through the API

`POST /api/providers/{name}/archive` MUST move an active provider's file into the archive; `POST /api/providers/{name}/restore` MUST move an archived provider's file back. Both MUST require the same-origin JSON write guard, respond `404` when the provider is not in the required state, and respond `409` when the destination already holds that name, leaving the files unchanged.

#### Scenario: archiving an active provider through the API

- **WHEN** a client POSTs to `/api/providers/foo/archive` and `foo` is active
- **THEN** the response status is `200`, `providers/foo.json` is gone, and `providers/archived/foo.json` exists

#### Scenario: restoring an archived provider through the API

- **WHEN** a client POSTs to `/api/providers/foo/restore` and `foo` is archived
- **THEN** the response status is `200`, `providers/archived/foo.json` is gone, and `providers/foo.json` exists

#### Scenario: archiving an already archived or unknown provider is rejected

- **WHEN** a client POSTs to `/api/providers/foo/archive` and `foo` is archived or does not exist
- **THEN** the response status is `404` and no file is moved

#### Scenario: restoring an active or unknown provider is rejected

- **WHEN** a client POSTs to `/api/providers/foo/restore` and `foo` is active or does not exist
- **THEN** the response status is `404` and no file is moved

#### Scenario: archiving or restoring over an existing destination name is refused

- **WHEN** the destination directory already holds a file with the provider's name
- **THEN** the response status is `409` and both files are unchanged

#### Scenario: an archive request without the same-origin JSON guard is rejected

- **WHEN** a client sends `POST /api/providers/foo/archive` without a JSON content type or from another origin
- **THEN** the request is rejected and no file is moved

### Requirement: provider endpoints resolve names across active and archived locations

`GET`, `PUT`, `DELETE /api/providers/{name}` and the copy endpoint MUST resolve a provider name in the active directory or, when not active, in the archive. A `PUT` MUST verify the provider is still at the location it resolved to before writing; when the file has moved in the meantime, it MUST respond `409` and MUST NOT recreate a file at the old location. The quota and usage endpoints MUST treat an archived provider as not an active provider and reject it with `404`.

#### Scenario: an archived provider can be updated and deleted through its name

- **WHEN** a client PUTs or DELETEs `/api/providers/foo` and `foo` exists only in the archive
- **THEN** the operation applies to `providers/archived/foo.json` with the same validation, backup and entity-tag rules as an active provider

#### Scenario: saving after the provider moved is rejected

- **WHEN** a client read active `foo`, `foo` is then archived, and the client PUTs `/api/providers/foo` with the tag it read
- **THEN** the response status is `409` and no `providers/foo.json` is recreated

#### Scenario: quota and usage endpoints reject an archived provider

- **WHEN** a client requests `/api/providers/foo/quota`, `/api/providers/foo/usage` or `/api/providers/foo/quota/refresh` and `foo` is archived
- **THEN** the response status is `404`

### Requirement: the console marks archived providers in the provider list

The console's provider list MUST show archived providers alongside active providers, with active providers first and archived ones after. Each archived provider's name in the sidebar MUST carry the suffix `[已归档]`; an active provider's name MUST NOT carry it. Selecting an archived provider MUST load its configuration from the archive and show the archived file path `~/.cc-launcher/providers/archived/<name>.json` in the page header.

#### Scenario: an archived provider carries the suffix in the sidebar

- **WHEN** the console renders the provider list and one provider is archived
- **THEN** that provider's sidebar entry shows its name followed by `[已归档]`

#### Scenario: an active provider has no archived suffix

- **WHEN** the console renders the provider list and a provider is active
- **THEN** its sidebar entry does not show `[已归档]`

#### Scenario: archived providers are listed after active providers

- **WHEN** the console renders the provider list with active and archived providers
- **THEN** every archived entry appears after every active entry

#### Scenario: selecting an archived provider shows the archived path

- **WHEN** the user selects an archived provider in the sidebar
- **THEN** the editor loads the archived file and the page header shows `~/.cc-launcher/providers/archived/<name>.json`

### Requirement: the console offers archive and restore actions

The provider editor's title row MUST offer an archive action for an active provider and a restore action for an archived provider, immediately before the delete action; save MUST remain first. Archiving MUST ask for confirmation (warning that unsaved edits are lost); restoring MUST apply immediately. After either action the list MUST refresh with the same provider still selected in its new state; a failure MUST show an error and keep the selection.

#### Scenario: an active provider's title row offers archive before delete

- **WHEN** the user opens an active provider
- **THEN** the title row actions are, in order: save, copy, archive, delete

#### Scenario: an archived provider's title row offers restore before delete

- **WHEN** the user opens an archived provider
- **THEN** the title row actions are, in order: save, copy, restore, delete

#### Scenario: archiving asks for confirmation and updates the list

- **WHEN** the user confirms the archive action on an active provider
- **THEN** the file is moved into the archive, the list refreshes, the provider stays selected, and its sidebar entry carries `[已归档]`

#### Scenario: the archive confirmation warns about unsaved edits

- **WHEN** the user opens the archive confirmation while the editor holds changes that were not saved
- **THEN** the confirmation states that those unsaved edits will be lost

#### Scenario: a failed archive shows an error and keeps the selection

- **WHEN** the archive request is rejected by the server
- **THEN** the title row status shows an error and the same provider remains selected

#### Scenario: cancelling the archive confirmation changes nothing

- **WHEN** the user dismisses the archive confirmation
- **THEN** no file is moved and the provider remains active

#### Scenario: restoring updates the list and keeps the selection

- **WHEN** the user triggers restore on an archived provider
- **THEN** the file is moved back to the active directory, the list refreshes, the provider stays selected, and the `[已归档]` suffix is gone

### Requirement: an archived provider stays editable and shows no live quota or usage

Archived providers MUST remain editable and copyable in the console. For an archived provider the quota and usage cards MUST NOT request or refresh quota or usage; they MUST show a note that the provider is archived.

#### Scenario: an archived provider can still be edited and saved

- **WHEN** the user edits an archived provider's configuration and saves it
- **THEN** the archived file is updated under the same validation, backup and entity-tag rules as an active provider

#### Scenario: archived providers do not show live quota or usage

- **WHEN** the user selects an archived provider
- **THEN** the console sends no quota or usage request for it and both cards show a note that the provider is archived
