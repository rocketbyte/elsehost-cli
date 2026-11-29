## ADDED Requirements

### Requirement: Processes
A script service SHALL accept `processes`, a mapping of process names to commands, instead of `script`; names SHALL follow service-name rules, commands SHALL NOT be empty, and declaring both `script` and `processes` SHALL be an error. Processes SHALL keep their order when written.

#### Scenario: Script and processes together
- **WHEN** a service declares both `script` and `processes`
- **THEN** validation fails at `services.<name>.processes`

#### Scenario: Process order
- **WHEN** a manifest with processes `web` then `api` is written back
- **THEN** `web` comes before `api`
