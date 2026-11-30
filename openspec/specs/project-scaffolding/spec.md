# project-scaffolding Specification

## Purpose

Creates a starting `offload.yml` from what the runtime can detect in a project,
so developers begin from a working draft they own and can correct.

## Requirements

### Requirement: Scaffold a manifest from detection
`offload init` SHALL detect the project and write `offload.yml` at the project root describing the detected services, so that the file runs the project as detected without further edits when detection is confident.

#### Scenario: Node app
- **WHEN** `offload init` runs in a folder with a Next.js app using pnpm
- **THEN** `offload.yml` declares a script service with a Node toolchain image, the pnpm install step, the dev script, and port 3000

#### Scenario: Compose project
- **WHEN** `offload init` runs in a folder with `compose.yaml`
- **THEN** `offload.yml` declares `compose: compose.yaml` and no services

### Requirement: Guesses are marked in the file
Every value the runtime guessed rather than read from the project SHALL be followed by a `TODO(offload)` comment explaining what was assumed, and the command SHALL list the guesses.

#### Scenario: Guessed port
- **WHEN** an app's port comes from the framework default
- **THEN** the port line carries a `TODO(offload)` comment saying it's the framework default, and `init` prints that it guessed the port

#### Scenario: Nothing detected
- **WHEN** no app, service, or Compose file is found
- **THEN** `offload.yml` contains a commented example service with a `TODO(offload)` note, and `init` says it couldn't detect how to run the project

### Requirement: Detection steps are reported
`offload init` and `offload detect` SHALL print each detection step (what was found and why) as it decides, and `--json` SHALL return the same steps.

#### Scenario: Monorepo
- **WHEN** `offload init` runs in a Turborepo with two apps
- **THEN** the output names the workspace tool and each app with its framework, command source, and port source

### Requirement: Never overwrite developer files
`offload init` SHALL refuse to replace an existing manifest unless `--force` is given, and SHALL refuse to replace a session-format `offload.yml` unless `--force` is given.

#### Scenario: Manifest exists
- **WHEN** `offload init` runs where `offload.yml` already exists
- **THEN** it fails without changing the file and suggests `offload detect` to compare or `--force` to replace it

### Requirement: Detection never runs on its own once a manifest exists
After a manifest exists, the runtime SHALL NOT change it; `offload detect` SHALL only print what it would generate.

#### Scenario: Detect with a manifest
- **WHEN** `offload detect` runs where `offload.yml` exists
- **THEN** it prints the detected draft and notes that the existing manifest is what runs, without writing anything

### Requirement: First start scaffolds
`offload up` in a folder with no `offload.yml` SHALL scaffold the manifest as `offload init` would, tell the user it did so and where the guesses are, and then start the project from it.

#### Scenario: First up
- **WHEN** `offload up homelab` runs in a folder with a FastAPI app and no `offload.yml`
- **THEN** it writes `offload.yml`, prints that it created it, and starts the project from that file

### Requirement: Detection reads safely
Detection SHALL read only files inside the project, SHALL NOT follow symbolic links that leave it, SHALL limit the size of files it reads, and SHALL NOT execute project code.

#### Scenario: Symbolic link out of the project
- **WHEN** `package.json` is a symbolic link to a file outside the project
- **THEN** detection ignores it and reports that it skipped the link

### Requirement: Sandboxes for apps that aren't dockerized
Detection SHALL draft one sandbox service per toolchain for apps without a Dockerfile when several apps share it, or when a workspace's shared install can move into it. Apps with a Dockerfile and supporting services SHALL stay separate services, and `--separate-services` SHALL draft a service per app.

#### Scenario: Workspace with two apps
- **WHEN** a pnpm workspace has apps `api` and `worker` that use PostgreSQL
- **THEN** the draft has a `dev` sandbox with processes `api` and `worker` and a `postgres` service

#### Scenario: Mixed toolchains
- **WHEN** a project has a Node.js app, a Python app, and a Dockerfile app
- **THEN** each stays its own service

### Requirement: Sandbox contents
A drafted sandbox SHALL install once, run library builds in `before`, use the image version that the workspace root declares when its apps ask for different ones (or else the newest), run each app as a process from its folder with the settings that differ between apps, and declare the union of its apps' ports and supporting services. Guesses about its apps SHALL be marked on the sandbox's matching fields.

#### Scenario: Different versions
- **WHEN** one app asks for Node.js 22 and another for 24, and the workspace root's `.nvmrc` says 22
- **THEN** the sandbox uses Node.js 22 and its image is marked as a guess

#### Scenario: Guesses follow the apps
- **WHEN** an app's port is a guess and the app moves into a sandbox
- **THEN** the guess is marked on that port's line in the sandbox

### Requirement: Task-runner dependencies run once
In a Turborepo or Nx sandbox, the tasks that the apps' dev tasks depend on SHALL run once in `before`, in one task-runner run for every app, and each app SHALL start without them. Dependencies that can't run ahead of an app (long-running ones, or ones Offload can't read) SHALL be left to the app and marked as a guess.

#### Scenario: Libraries built once
- **WHEN** two Turborepo apps' `dev` tasks depend on `^build`
- **THEN** `before` runs `turbo run build` for both apps' dependencies, and each app runs `turbo run dev --only`

#### Scenario: Long-running dependency
- **WHEN** an app's `dev` task depends on `^dev`
- **THEN** the app keeps running it, and the draft marks it

### Requirement: Nx projects are found as Nx finds them
Detection SHALL treat every folder with a `project.json` as an Nx project, whether or not the package manager's workspaces include it, SHALL accept a dev server target that an official Nx plugin listed in `nx.json` adds from the project's config file, and SHALL skip projects without a dev server target when `nx.json` lists its plugins.

#### Scenario: Apps excluded from pnpm's workspaces
- **WHEN** `pnpm-workspace.yaml` excludes `apps/**` and apps there have `project.json` files with serve targets
- **THEN** detection drafts those apps

#### Scenario: A Vite app's inferred target
- **WHEN** `nx.json` lists `@nx/vite/plugin` and an app has `vite.config.ts` but no serve target in `project.json`
- **THEN** detection drafts its serve target without marking it as a guess

### Requirement: Apps in one sandbox listen on different ports
When drafted apps that share a sandbox use the same container port, detection SHALL move the ones it can (through `PORT`, or a `--port` argument for Nx dev servers) to free ports, and SHALL flag the ones it can't.

#### Scenario: Two APIs on port 3000
- **WHEN** two apps in one sandbox both default to port 3000 through `PORT`
- **THEN** the second listens on another port, set with `PORT`, with a note

### Requirement: Drafted apps keep their settings
A drafted sandbox with several apps SHALL give each process its folder as `working_dir`, its own variables as `env`, and its ports as `ports`, with their guesses marked on those fields, instead of writing them into the command.

#### Scenario: Two apps with their own ports
- **WHEN** a workspace has apps `api` on port 3000 and `worker` on port 8081
- **THEN** each process lists its port and sets `PORT` in its `env`, and its command is the app's own

### Requirement: No unreachable debuggers
Drafted Nx Node.js apps SHALL run with their debugger turned off, since apps in one sandbox would all open it on the same port, and it can't be reached from outside the container.

#### Scenario: Nx Node.js app
- **WHEN** an Nx app's serve target uses `@nx/js:node`
- **THEN** its command adds `--inspect=false`
