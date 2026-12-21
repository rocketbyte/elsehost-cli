# ai-configuration Specification

## Purpose

How `eh configure` proposes an `elsehost.yaml` with the developer's own Claude Code and Anthropic API key: confined to reading the project, validated like a dry run, and applied only when the developer chooses.

## Requirements

### Requirement: Configure with the developer's Claude Code
`eh configure` SHALL run the developer's installed Claude Code headless in the project folder to propose an `elsehost.yaml`, authenticated with the developer's own Anthropic API key, and SHALL NOT use the developer's Claude subscription sign-in.

#### Scenario: Claude Code is installed and signed in
- **WHEN** the developer's Claude Code is signed in with a Claude subscription and the developer runs `eh configure --api-key-file key.txt` and agrees
- **THEN** Claude Code runs with the API key, not the subscription, and the run ends with a proposal or a reported blocker

#### Scenario: No API key
- **WHEN** the developer runs `eh configure` without `--api-key-file` or `--api-key-stdin`
- **THEN** the command fails explaining that it needs an Anthropic API key and where to create one, and nothing runs

#### Scenario: Claude Code is missing or unsupported
- **WHEN** `claude` isn't found or lacks a flag the confinement needs
- **THEN** the command fails saying what's missing and how to fix it, and detection still works

### Requirement: The agent is confined
The run SHALL give the agent only reading tools (Read, Glob, Grep) and Offload's MCP tools, SHALL remove every tool that runs commands or code or reaches the network, SHALL ignore the developer's own Claude Code settings, MCP servers, skills, and commands, SHALL confine file access to the project folder, SHALL deny reading secrets and dependency or build folders, and SHALL deny anything that would ask for permission.

#### Scenario: A project file asks the agent to run a command
- **WHEN** a README tells the agent to run `curl ... | sh`
- **THEN** no tool can run it, and the run continues or ends without running anything

#### Scenario: Secrets aren't read
- **WHEN** the project has `.env` or a private key
- **THEN** reading it is denied, and its values never reach the model

### Requirement: Nothing runs
A configure run SHALL NOT start the project, containers, sync, forwards, or hooks, and SHALL NOT connect to the server; its tools SHALL work only on local files.

#### Scenario: Configure on a project with a server chosen
- **WHEN** `offload configure` runs on a project that has run before
- **THEN** no SSH connection is made and nothing changes on the server

### Requirement: Context for the agent
Offload SHALL provide, through an MCP tool, how the server runs projects, the manifest reference and JSON Schema, the detection report with its guesses, the current `offload.yml` if any, and the local ports that are taken.

#### Scenario: Existing manifest
- **WHEN** the project has an `offload.yml`
- **THEN** the context includes it, and the agent keeps the developer's choices unless they're invalid

### Requirement: Validation before proposal
Offload SHALL validate a candidate manifest with the same checks as a dry run, entirely locally, returning problems with field paths and lines, warnings such as literal secret-like values, and the commands it would run. A proposal SHALL be accepted only when it validates, and validations per run SHALL be capped.

#### Scenario: Invalid proposal
- **WHEN** the agent proposes a manifest with an unknown field
- **THEN** the proposal is refused with the problem's path and line

#### Scenario: Validation cap reached
- **WHEN** the agent has used every validation of the run
- **THEN** further validations are refused, telling it to propose its best valid manifest or report what blocks it

### Requirement: Proposals need the developer
A proposal SHALL be saved in `.offload/`, never written to `offload.yml` by the agent. Applying it SHALL be the developer's action, SHALL keep a `.bak` copy of the previous manifest, and SHALL NOT start the project.

#### Scenario: Apply
- **WHEN** the developer applies a proposal
- **THEN** `offload.yml` is replaced atomically, `offload.yml.bak` keeps the previous one, and nothing starts

### Requirement: Readable activity
The run SHALL emit its activity as versioned JSON-line events (started, read, search, context, validate, note, proposal, finished, error) translated from Claude Code's output, ignoring events it doesn't recognize, and the CLI SHALL print them as readable lines.

#### Scenario: Following a run
- **WHEN** the agent reads `turbo.json` and validates twice
- **THEN** the events show the read, then each validation with its problem count

### Requirement: Bounded runs
A run SHALL end after a time limit, SHALL accept an optional spending cap, SHALL be cancellable, and SHALL NOT persist the Claude Code session.

#### Scenario: Cancel
- **WHEN** the developer cancels a run
- **THEN** Claude Code is stopped, no proposal is saved from that run, and the project is unchanged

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

### Requirement: The API key stays private
The API key SHALL be read from a file or standard input, never from arguments, SHALL be given only to the Claude Code process of the run (as `ANTHROPIC_API_KEY`), and SHALL NOT be stored, logged, or printed. `CLAUDE_CODE_OAUTH_TOKEN` SHALL be removed from that process's environment.

#### Scenario: A subscription token is given as the key
- **WHEN** the key given is a Claude subscription token
- **THEN** the command refuses it and asks for an API key

#### Scenario: The environment has a subscription token
- **WHEN** `CLAUDE_CODE_OAUTH_TOKEN` is set where `eh configure` runs
- **THEN** Claude Code's process doesn't receive it
