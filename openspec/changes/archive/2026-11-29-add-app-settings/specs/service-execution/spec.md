## ADDED Requirements

### Requirement: Settings apply in layers
An app SHALL get its service's `env`, then the chosen environment's `env` (in `install` and `before` too), then its own `env`, then the variables of the apps it uses that run, each overriding the last. A process with `working_dir` SHALL run there.

#### Scenario: Environment and app variables
- **WHEN** the service sets `LEVEL=service`, the chosen environment `LEVEL=environment`, and the process `LEVEL=process`
- **THEN** the process sees `LEVEL=process`, and the environment's other variables

### Requirement: App readiness
A process with a `healthcheck` SHALL be reported as starting until its check passes, without being restarted by it.

#### Scenario: A slow app
- **WHEN** a process runs, but its health check doesn't pass yet
- **THEN** `offload status` shows it as starting
