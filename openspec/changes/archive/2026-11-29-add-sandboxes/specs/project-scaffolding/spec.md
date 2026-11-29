## ADDED Requirements

### Requirement: Sandboxes for apps that aren't dockerized
Detection SHALL draft one sandbox service per toolchain for apps without a Dockerfile when several apps share it, or when a workspace's shared install can move into it. Apps with a Dockerfile and supporting services SHALL stay separate services, and `--separate-services` SHALL draft a service per app.

#### Scenario: Workspace with two apps
- **WHEN** a pnpm workspace has apps `api` and `worker` that use PostgreSQL
- **THEN** the draft has a `dev` sandbox with processes `api` and `worker` and a `postgres` service

#### Scenario: Mixed toolchains
- **WHEN** a project has a Node.js app, a Python app, and a Dockerfile app
- **THEN** each stays its own service

### Requirement: Sandbox contents
A drafted sandbox SHALL install once, run library builds in `before`, use the newest image version that its apps ask for, run each app as a process from its folder with the settings that differ between apps, and declare the union of its apps' ports and supporting services. Guesses about its apps SHALL be marked on the sandbox's matching fields.

#### Scenario: Different versions
- **WHEN** one app asks for Node.js 22 and another for 24
- **THEN** the sandbox uses Node.js 24 and its image is marked as a guess

#### Scenario: Guesses follow the apps
- **WHEN** an app's port is a guess and the app moves into a sandbox
- **THEN** the guess is marked on that port's line in the sandbox
