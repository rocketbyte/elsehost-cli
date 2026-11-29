# app-selection Specification

## Purpose

TBD - created by archiving change add-app-selection. Update Purpose after archive.

## Requirements

### Requirement: Developers choose what runs on their computer
Offload SHALL let each developer choose which services and sandbox processes run, and the environment, and SHALL keep that choice on their computer only, outside `offload.yml`.

#### Scenario: Running a subset of apps
- **WHEN** a developer chooses two processes of a sandbox and starts the project
- **THEN** only the sandbox, the services it depends on, and those two processes start, and the other processes can be started later

#### Scenario: Choosing an environment
- **WHEN** `offload.yml` declares `environments` and a developer chooses one
- **THEN** script services get it in `$OFFLOAD_ENVIRONMENT`, and the first environment is used when none is chosen

#### Scenario: A name that's gone
- **WHEN** a chosen name is no longer in `offload.yml`
- **THEN** the project starts without it, with a warning

### Requirement: Apps start and stop one by one
While a project runs, Offload SHALL start and stop single services and sandbox processes without restarting the others, SHALL report each one's state, and SHALL update the developer's choice to match.

#### Scenario: Stopping an app in a sandbox
- **WHEN** a developer stops one process of a running sandbox
- **THEN** that process stops and stays stopped, and the sandbox's other processes keep running

#### Scenario: Starting an app whose sandbox isn't running
- **WHEN** a developer starts a process whose sandbox is stopped
- **THEN** the sandbox starts with that process

### Requirement: Names are unique across services and processes
`offload.yml` SHALL be invalid when a process has the same name as a service or as another sandbox's process.

#### Scenario: A process named like a service
- **WHEN** a sandbox has a process named `api` and a service is named `api`
- **THEN** validation reports the process, asking to rename one

### Requirement: The desktop app shows and controls what runs
The desktop app SHALL list every service and sandbox process with a choice before the project starts, an environment picker when environments are declared, and an on/off control with the live state of each while it runs.

#### Scenario: Turning an app off while running
- **WHEN** the developer switches off a running app
- **THEN** the app stops, the others keep running, and its state shows as stopped
