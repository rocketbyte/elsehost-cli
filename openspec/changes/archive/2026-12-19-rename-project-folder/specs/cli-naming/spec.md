## MODIFIED Requirements

### Requirement: Projects use elsehost.yml
The project file SHALL be found as `elsehost.yaml`, `elsehost.yml`, `offload.yml`, then `offload.yaml`. New project files SHALL be written as `elsehost.yaml`. Messages SHALL name the project's actual file. A folder with both an `elsehost` and an `offload` project file SHALL be refused with an error naming both.

#### Scenario: Existing project
- **WHEN** a project has only `offload.yml`
- **THEN** it starts, stops and is edited as before, and messages name `offload.yml`

#### Scenario: New project
- **WHEN** a developer runs `eh init` in a folder without a project file
- **THEN** `elsehost.yaml` is created

#### Scenario: Both files
- **WHEN** a folder has `elsehost.yaml` and `offload.yml`
- **THEN** commands that read the project fail with an error naming both files, and nothing runs

## ADDED Requirements

### Requirement: Projects keep their state in .elsehost
Each project's generated files and this computer's state SHALL be kept in `.elsehost/`. A project with `.offload/` from before the rename SHALL have it renamed to `.elsehost/` when a command opens the project while it isn't running. A running project SHALL keep using `.offload/` until it stops. On the server, the first start after the rename SHALL keep the old folder's package caches and tools, and remove the rest of it.

#### Scenario: Stopped project from before the rename
- **WHEN** a command opens a stopped project that has `.offload/`
- **THEN** the folder is renamed to `.elsehost/` and the command uses it

#### Scenario: Running project from before the rename
- **WHEN** a project started by an earlier version is running from `.offload/`
- **THEN** status, ports, sharing and stopping work as before, and the folder is renamed after it stops

#### Scenario: Server caches
- **WHEN** a renamed project starts on a server that has its old `.offload/home`
- **THEN** the caches move to `.elsehost/home` and `.offload/` is removed
