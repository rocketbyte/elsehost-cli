## ADDED Requirements

### Requirement: Uses follow what runs
An app SHALL get the variables of what it uses only while that service or process is chosen to run. Starting or stopping an app one by one SHALL tell the running containers, and restart the apps that use it, leaving the others running.

#### Scenario: Starting a used API
- **WHEN** `web` uses `api`, both are in a running sandbox, and the developer runs `offload start api`
- **THEN** `api` starts, and `web` restarts with the variables it gets when `api` runs

#### Scenario: Running without the API
- **WHEN** `api` isn't chosen to run
- **THEN** `web` runs without those variables, with its own configuration's defaults
