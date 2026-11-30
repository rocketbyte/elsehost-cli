## ADDED Requirements

### Requirement: Environments with variables
`environments` SHALL accept a list of names, or a mapping from names to settings with `env`, keeping their order. Variable names SHALL be validated like a service's `env`.

#### Scenario: An environment's variables
- **WHEN** `environments` maps `test` to `{env: {APP_ENV: test}}`
- **THEN** the manifest is valid, `test` can be chosen, and script services and their apps get `APP_ENV=test` in it

### Requirement: App settings
A process SHALL accept `command` and, optionally, `working_dir`, `environments`, `env`, `ports`, `uses`, and `healthcheck`, validated like the matching service fields. A service's container ports and its processes' ports SHALL be unique within the service, and local ports unique across the manifest.

#### Scenario: Two apps on one port
- **WHEN** two processes of a sandbox list container port 3000
- **THEN** validation reports the second one's port

### Requirement: Uses
`uses` SHALL map names of services or processes to variables, on a process or a script service. A name that doesn't exist, or the app itself, SHALL be reported.

#### Scenario: A misspelled app
- **WHEN** a process uses `apy`, and there's no service or process named so
- **THEN** validation reports `uses.apy`

### Requirement: Resource limits
Every service SHALL accept `resources` with a positive `cpus` and a `memory` size, and its container SHALL be limited to them.

#### Scenario: Memory limit
- **WHEN** a service has `resources: {memory: 4g}`
- **THEN** its container may use at most 4 GB of memory
