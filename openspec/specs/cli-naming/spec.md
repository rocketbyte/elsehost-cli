# cli-naming Specification

## Purpose

Defines the names people use for Elsehost's command line: the command `eh`
(also installed as `elsehost`), the project file `elsehost.yaml`, and the
project's state folder `.elsehost/`. The names from before the rename,
`offload`, `offload.yml` and `.offload/`, keep working, so existing projects,
scripts and installs aren't broken.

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

### Requirement: Installation adds every command form
Installing the runtime SHALL provide `eh`, `elsehost` and `offload` on the PATH, all running the installed version. It SHALL NOT replace an `eh`, `elsehost` or `offload` that belongs to another program.

#### Scenario: Upgrade from offload
- **WHEN** a developer who installed `offload` installs this version
- **THEN** `eh`, `elsehost` and `offload` all run the new version

#### Scenario: Name taken
- **WHEN** another program is already installed as `eh` in the install folder
- **THEN** that program is left alone and the installer says to use `elsehost`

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
