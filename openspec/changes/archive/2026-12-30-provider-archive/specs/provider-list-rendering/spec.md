# Spec Delta

## MODIFIED Requirements

### Requirement: Manager.List() returns providers sorted by Order then Name
`Manager.List()` MUST return the active (non-archived) providers sorted by `(Order asc, Name asc)` using a stable sort. Entries where `Error != ""` MUST be included in the result (one bad provider MUST NOT hide others) and MUST be sorted by the same rule. Archived providers, stored under `~/.cc-launcher/providers/archived/`, MUST NOT be returned by `Manager.List()`.

`Manager.ListAll()` MUST return both active and archived providers, each entry carrying an `Archived` flag. Active entries MUST come before archived entries, and each group MUST be sorted by the same `(Order asc, Name asc)` rule. Archived entries MUST carry the same metadata as active entries (`Note`, `Order`, `Error`, validation errors, quota / credential flags). When the same name exists in both the active directory and the archive, `ListAll()` MUST report the active entry only.

#### Scenario: Three providers with distinct order
- **WHEN** `~/.cc-launcher/providers/` contains `alpha.json` (order=20), `bravo.json` (order=5), `charlie.json` (order=10), all with valid `env` blocks
- **THEN** `Manager.List()` returns entries in order: `bravo, charlie, alpha` (regardless of underlying filesystem read order)

#### Scenario: Providers with same order fall back to name
- **WHEN** `bravo.json` and `alpha.json` both have `order = 5`
- **THEN** `Manager.List()` returns `alpha, bravo` (alphabetical tiebreak)

#### Scenario: Providers without order sort by name
- **WHEN** `charlie.json` and `alpha.json` have no `order` field (default `0`)
- **THEN** `Manager.List()` returns `alpha, charlie`

#### Scenario: Errored providers are included and sorted normally
- **WHEN** `bravo.json` has invalid JSON and `alpha.json` has valid `order = 0` (default; no `order` field)
- **THEN** `Manager.List()` returns `alpha` first, then `bravo` (with `Error` populated); neither entry is silently dropped. The order between them falls back to `Name` ascending (both have `Order = 0`).

#### Scenario: archived providers are excluded from Manager.List()
- **WHEN** `~/.cc-launcher/providers/archived/` contains `old.json` and the providers directory contains `alpha.json`
- **THEN** `Manager.List()` returns only `alpha`, and `Manager.ListAll()` returns `alpha` (not archived) followed by `old` (archived)

#### Scenario: archived entries come after active entries
- **WHEN** active `zeta` has `order = 100` and archived `alpha` has `order = 0`
- **THEN** `Manager.ListAll()` returns `zeta` before `alpha`, because active entries precede archived entries

#### Scenario: archived entries carry their metadata
- **WHEN** an archived provider has a `note`, an `order`, or invalid JSON
- **THEN** its `Manager.ListAll()` entry carries that note, order or error the same way an active entry would

#### Scenario: an active entry shadows a same-named archived entry
- **WHEN** both `providers/foo.json` and `providers/archived/foo.json` exist
- **THEN** `Manager.ListAll()` returns only the active `foo` entry, with `Archived = false`
