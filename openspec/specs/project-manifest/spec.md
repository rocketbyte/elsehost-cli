# project-manifest Specification

## Purpose

Defines `offload.yml`, the developer-owned project manifest that describes how a
project runs on a server: its services, hooks, and sync settings.

## Requirements

### Requirement: Manifest is the source of truth
The runtime SHALL run a project exactly as its manifest (`offload.yml` with a `version` field) describes, and SHALL NOT add, remove, or change services based on detection when a manifest exists.

#### Scenario: Detection does not override the manifest
- **WHEN** a manifest declares only a `web` service and the folder also contains a Python app
- **THEN** `offload up` runs only `web`

#### Scenario: Manifest edits apply on the next start
- **WHEN** a developer changes a service's script in the manifest and runs `offload up`
- **THEN** the service runs the new script

### Requirement: Strict validation with locations
The runtime SHALL reject a manifest with unknown fields, wrong types, or invalid values, and SHALL report each problem with the field path and, where available, the line number.

#### Scenario: Typo in a field name
- **WHEN** a service has `scrpit: pnpm dev`
- **THEN** the command fails and names the line and the unknown field `scrpit`

#### Scenario: Invalid value
- **WHEN** a service declares port `70000`
- **THEN** the command fails with an error naming `services.web.ports[0]`

### Requirement: Supported versions
The manifest SHALL declare `version: 1`, and the runtime SHALL reject versions it doesn't support with a message saying which version it reads.

#### Scenario: Newer manifest
- **WHEN** a manifest declares `version: 2`
- **THEN** the command fails saying the runtime reads version 1

### Requirement: Service run modes
Each service SHALL run in exactly one mode: `script` (with a toolchain `image` or `build`), `image` without `script`, or `build` without `script`. A service matching none or several modes SHALL be rejected.

#### Scenario: Script service
- **WHEN** a service declares `script: pnpm dev` and `image: node:22-bookworm`
- **THEN** it is accepted as a script service

#### Scenario: Script without a toolchain
- **WHEN** a service declares `script: pnpm dev` without `image` or `build`
- **THEN** validation fails asking for an image or build to run the script in

#### Scenario: Script-only fields on a container service
- **WHEN** an image service without `script` declares `install` or `before`
- **THEN** validation fails saying those fields need a script

#### Scenario: Container service with a command
- **WHEN** a service declares `image: redis:7` and `command: redis-server --appendonly yes`
- **THEN** it is accepted as an image service that overrides the image's command

### Requirement: Service names
Service names SHALL consist of lowercase letters, digits, dashes, and underscores, start with a letter or digit, and be at most 63 characters.

#### Scenario: Invalid name
- **WHEN** a manifest declares a service named `Web App`
- **THEN** validation fails naming the service

### Requirement: Ports
A service SHALL declare ports as `"<container>"` or `"<local>:<container>"`, where the local port is where it opens on this computer and defaults to the container port.

#### Scenario: Local port differs
- **WHEN** a service declares `ports: ["8080:3000"]`
- **THEN** the app listening on 3000 in its container opens at `localhost:8080`

#### Scenario: Duplicate local ports
- **WHEN** two services declare the same local port
- **THEN** validation fails naming both services

### Requirement: Dependencies between services
A service SHALL be able to list services it depends on in `depends_on`, and every listed service MUST exist in the manifest; dependency cycles SHALL be rejected.

#### Scenario: Unknown dependency
- **WHEN** `web` depends on `db` and no `db` service exists
- **THEN** validation fails naming `services.web.depends_on`

#### Scenario: Cycle
- **WHEN** `a` depends on `b` and `b` depends on `a`
- **THEN** validation fails describing the cycle

### Requirement: Paths stay inside the project
Paths in the manifest (working directories, build contexts, Dockerfiles, env files, Compose file, and bind mount sources) SHALL be relative and resolve inside the project folder.

#### Scenario: Escaping path
- **WHEN** a service declares `working_dir: ../other`
- **THEN** validation fails naming the field

### Requirement: Lifecycle hooks
The manifest SHALL accept hooks for `before_start`, `after_start`, `before_stop`, and `after_stop`, each a list of commands that run on the server in the project folder, or on this computer when written as `{ local: <command> }`.

#### Scenario: Server hook
- **WHEN** `before_start` contains `./scripts/migrate.sh`
- **THEN** the hook is accepted as a server hook

#### Scenario: Local hook
- **WHEN** `before_start` contains `{ local: npm run codegen }`
- **THEN** the hook is accepted as a hook that runs on this computer

### Requirement: Compose projects
The manifest SHALL accept `compose: <file>` to run a Compose file instead of `services`, and SHALL reject a manifest that declares both.

#### Scenario: Compose with hooks
- **WHEN** a manifest declares `compose: compose.yaml` and a `before_start` hook
- **THEN** it is accepted, and the hook runs before the Compose project starts

#### Scenario: Both compose and services
- **WHEN** a manifest declares `compose` and `services`
- **THEN** validation fails saying to choose one

### Requirement: Sync ignores
The manifest SHALL accept `sync.ignore`, a list of extra paths that aren't synced, in addition to the runtime's default ignores.

#### Scenario: Extra ignore
- **WHEN** `sync.ignore` lists `/uploads`
- **THEN** files under `uploads/` aren't synced in either direction

### Requirement: Disabled services
A service with `enabled: false` SHALL NOT run, and services that depend on it SHALL be rejected unless they are disabled too.

#### Scenario: Disabled dependency
- **WHEN** `db` has `enabled: false` and enabled `web` depends on `db`
- **THEN** validation fails naming `web`

### Requirement: Processes
A script service SHALL accept `processes`, a mapping of process names to commands, instead of `script`; names SHALL follow service-name rules, commands SHALL NOT be empty, and declaring both `script` and `processes` SHALL be an error. Processes SHALL keep their order when written.

#### Scenario: Script and processes together
- **WHEN** a service declares both `script` and `processes`
- **THEN** validation fails at `services.<name>.processes`

#### Scenario: Process order
- **WHEN** a manifest with processes `web` then `api` is written back
- **THEN** `web` comes before `api`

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
