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

### Requirement: Apps run in the environments they support
Each process and script service SHALL be able to list the environments it supports, with the arguments its command takes in each. When the project starts in an environment, Offload SHALL add the listed arguments, SHALL run apps that list environments but not the chosen one with their own default, and SHALL say so before starting.

#### Scenario: An app with the chosen environment
- **WHEN** the project starts in `test` and an app lists `test: --configuration=test`
- **THEN** the app's command runs with `--configuration=test`

#### Scenario: An app without the chosen environment
- **WHEN** the project starts in `test` and an app lists only `development` and `production`
- **THEN** the app runs its command as it is, and the plan warns that it has no `test`

#### Scenario: An undeclared environment
- **WHEN** an app lists an environment that the top-level `environments` doesn't declare
- **THEN** validation reports it

### Requirement: Detection reads environments as Nx and Vite define them
Detection SHALL turn an Nx serve target's configurations into `--configuration=<name>` arguments, with the default configuration first, and SHALL turn a Vite app's mode files (except local, example, and template files) into `--mode=<mode>` arguments, under common environment names.

#### Scenario: A Vite app with mode files
- **WHEN** a Vite app inferred by `@nx/vite/plugin` has `.env.dev`, `.env.test`, and `.env.prod`
- **THEN** it supports development (`--mode=dev`), test (`--mode=test`), and production (`--mode=prod`)

#### Scenario: An app with neither
- **WHEN** an app has no configurations and no mode files
- **THEN** it lists no environments, and runs the same in every environment

### Requirement: Uses follow what runs
An app SHALL get the variables of what it uses only while that service or process is chosen to run. Starting or stopping an app one by one SHALL tell the running containers, and restart the apps that use it, leaving the others running.

#### Scenario: Starting a used API
- **WHEN** `web` uses `api`, both are in a running sandbox, and the developer runs `offload start api`
- **THEN** `api` starts, and `web` restarts with the variables it gets when `api` runs

#### Scenario: Running without the API
- **WHEN** `api` isn't chosen to run
- **THEN** `web` runs without those variables, with its own configuration's defaults
