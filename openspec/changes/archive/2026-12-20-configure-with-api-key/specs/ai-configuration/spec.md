## MODIFIED Requirements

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

## ADDED Requirements

### Requirement: The API key stays private
The API key SHALL be read from a file or standard input, never from arguments, SHALL be given only to the Claude Code process of the run (as `ANTHROPIC_API_KEY`), and SHALL NOT be stored, logged, or printed. `CLAUDE_CODE_OAUTH_TOKEN` SHALL be removed from that process's environment.

#### Scenario: A subscription token is given as the key
- **WHEN** the key given is a Claude subscription token
- **THEN** the command refuses it and asks for an API key

#### Scenario: The environment has a subscription token
- **WHEN** `CLAUDE_CODE_OAUTH_TOKEN` is set where `eh configure` runs
- **THEN** Claude Code's process doesn't receive it
