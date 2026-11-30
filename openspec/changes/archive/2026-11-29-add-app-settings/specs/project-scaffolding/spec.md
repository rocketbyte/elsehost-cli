## ADDED Requirements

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
