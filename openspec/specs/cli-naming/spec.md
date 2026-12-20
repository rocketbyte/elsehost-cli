# cli-naming Specification

## Purpose

Defines the names people use for Elsehost's command line: the command `eh`
(also installed as `elsehost`), and the project file `elsehost.yml`. The
names from before the rename, `offload` and `offload.yml`, keep working, so
existing projects, scripts and installs aren't broken.

## Requirements

### Requirement: The command is eh
The CLI SHALL be installed as `eh`, with `elsehost` as an equivalent long form. Help, usage, errors and hints SHALL name the command `eh`.

#### Scenario: Both forms
- **WHEN** a developer runs `eh up` or `elsehost up` in a project
- **THEN** both run the same command with the same result

#### Scenario: Help
- **WHEN** a developer runs `eh --help`
- **THEN** the usage shows `eh` and its commands

### Requirement: The offload command keeps working
Running the CLI as `offload` SHALL behave exactly as `eh`. When standard error is a terminal it SHALL print one notice that the command is now `eh`; it SHALL print nothing extra otherwise, so scripts and JSON output are unchanged.

#### Scenario: Interactive use
- **WHEN** a developer runs `offload status` in a terminal
- **THEN** the status is shown, with one line saying the command is now `eh`

#### Scenario: Scripts
- **WHEN** a script runs `offload up --dry-run --json` with standard error redirected
- **THEN** the output is identical to `eh up --dry-run --json`

### Requirement: Projects use elsehost.yml
The project file SHALL be found as `elsehost.yml`, `elsehost.yaml`, `offload.yml`, then `offload.yaml`. New project files SHALL be written as `elsehost.yml`. Messages SHALL name the project's actual file. A folder with both an `elsehost` and an `offload` project file SHALL be refused with an error naming both.

#### Scenario: Existing project
- **WHEN** a project has only `offload.yml`
- **THEN** it starts, stops and is edited as before, and messages name `offload.yml`

#### Scenario: New project
- **WHEN** a developer runs `eh init` in a folder without a project file
- **THEN** `elsehost.yml` is created

#### Scenario: Both files
- **WHEN** a folder has `elsehost.yml` and `offload.yml`
- **THEN** commands that read the project fail with an error naming both files, and nothing runs

### Requirement: Installation adds every command form
Installing the runtime SHALL provide `eh`, `elsehost` and `offload` on the PATH, all running the installed version. It SHALL NOT replace an `eh`, `elsehost` or `offload` that belongs to another program.

#### Scenario: Upgrade from offload
- **WHEN** a developer who installed `offload` installs this version
- **THEN** `eh`, `elsehost` and `offload` all run the new version

#### Scenario: Name taken
- **WHEN** another program is already installed as `eh` in the install folder
- **THEN** that program is left alone and the installer says to use `elsehost`
