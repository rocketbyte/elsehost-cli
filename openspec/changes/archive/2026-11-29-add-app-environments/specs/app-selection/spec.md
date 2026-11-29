## ADDED Requirements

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
