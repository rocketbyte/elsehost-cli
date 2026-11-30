## ADDED Requirements

### Requirement: Project tools for agents
`offload mcp project` SHALL serve, over stdio, tools that return the guide and schema with what detection finds, validate a candidate or the project's `offload.yml` as a dry run does, and return the selection and the project's status. Every tool SHALL be marked read-only, and none SHALL start, stop, or change anything.

#### Scenario: Checking the project's file
- **WHEN** an agent calls `validate_manifest` without a manifest
- **THEN** the project's `offload.yml` is checked, and nothing is written or run

### Requirement: Proposals use settings, not shell
The configure agent SHALL be instructed to write apps' folders, variables, and ports as process fields, environment-dependent variables as environments' `env`, and variables that depend on other apps running as `uses`, instead of shell logic in commands.

#### Scenario: A local API URL
- **WHEN** a project's dev script points its frontend at a local API only when the API runs locally
- **THEN** the proposal uses `uses` for that URL
