# desktop-project-configuration Specification

## Purpose

Defines how the desktop app shows, creates, and opens a project's manifest so
developers configure projects in the file they own.

## Requirements

### Requirement: Show how the project runs
For a manifest project, the app SHALL show each service with its mode (script, image, or build), command or image, ports, and dependencies, and SHALL list the project's hooks.

#### Scenario: Project with hooks
- **WHEN** a project's manifest has two services and a `before_start` hook
- **THEN** the Configuration tab lists both services and the hook

### Requirement: Create the manifest when adding a project
When the chosen folder has no `offload.yml`, the Add project dialog SHALL show the detected draft, its detection steps, and its guesses, and SHALL write the manifest when the project is added.

#### Scenario: Add a detected project
- **WHEN** the user adds a folder with a Vite app and no `offload.yml`
- **THEN** the dialog shows the draft with its guessed port marked, and adding the project creates `offload.yml`

#### Scenario: Folder with a manifest
- **WHEN** the chosen folder already has `offload.yml`
- **THEN** the dialog shows the manifest's services and doesn't change the file

### Requirement: Edit in the developer's editor
The app SHALL offer to open `offload.yml` in the system's default editor and SHALL refresh the project view when the app regains focus or the user asks it to.

#### Scenario: Edit and refresh
- **WHEN** the user opens the manifest, changes a port, saves, and returns to the app
- **THEN** the project view shows the new port without restarting the app

### Requirement: Show manifest errors
When the manifest is invalid, the app SHALL show each error with its field and line, and SHALL disable starting the project until the errors are fixed.

#### Scenario: Typo
- **WHEN** the manifest has an unknown field on line 12
- **THEN** the project shows "line 12" with the field name and the Start button is disabled

### Requirement: Writes limited to chosen projects
The app SHALL create or modify files only in folders the user chose in the current session or in saved projects.

#### Scenario: Unexpected path
- **WHEN** the renderer asks to create a manifest in a folder that isn't a saved project or a folder chosen in this session
- **THEN** the request is rejected

### Requirement: Older runtimes
The app SHALL keep working with a runtime that doesn't report manifest fields, hiding manifest views.

#### Scenario: Runtime 0.19
- **WHEN** the bundled runtime doesn't include `manifest` in its JSON output
- **THEN** projects still start and stop, and the manifest views are hidden

### Requirement: Offer Claude Code configuration
When Claude Code is found and supported, the app SHALL offer to configure a project with it when the project has no manifest or its draft has guesses, and SHALL ask for consent before the first run in a project, explaining what the agent can and can't do and that usage is billed to the developer's Anthropic account.

#### Scenario: Claude Code not installed
- **WHEN** Claude Code isn't found
- **THEN** the offer isn't shown, and the project is set up with detection as before

### Requirement: Show the run's activity
The app SHALL show a run's events as a timeline (files read, searches, validations with their results, the agent's notes) with a cancel action.

#### Scenario: Validation failed then passed
- **WHEN** a validation reports two problems and the next one passes
- **THEN** the timeline shows both, with the problems of the first

### Requirement: Review before applying
The app SHALL show a proposal as a diff against the current manifest, with its validation result, summary, the commands it would run highlighted, guesses, warnings, and open questions, and SHALL let the developer apply it, discard it, or answer the questions in a new run. Applying SHALL NOT start the project.

#### Scenario: Commands are highlighted
- **WHEN** a proposal adds a `before_start` hook
- **THEN** the review lists the hook's command among the commands that would run on the server

### Requirement: This computer as a host in the app
Elsehost SHALL offer "This computer" as a host. It's added after the runtime's checks for `local` pass, and it has no connection settings. Projects SHALL run on it, stop, and share as they do on other hosts. Saved hosts from earlier versions SHALL keep working unchanged.

#### Scenario: Add this computer
- **WHEN** Docker runs on this computer and the developer chooses Add host → This computer
- **THEN** the host is added, its status shows this computer's Docker, and projects can be started on it

#### Scenario: Upgrade
- **WHEN** Elsehost 0.5.0 opens state saved by 0.4.0
- **THEN** every saved host is an SSH host, and nothing else changes

### Requirement: The app keeps the API key private
The app SHALL ask for the developer's Anthropic API key, SHALL save it only when the operating system can encrypt it, SHALL never send a saved key to the renderer, and SHALL hand it to the runtime on standard input.

#### Scenario: No saved key
- **WHEN** the developer starts a run without a saved key
- **THEN** the app asks for one, and saves it encrypted if the developer chooses and the operating system can encrypt it

#### Scenario: Forgetting the key
- **WHEN** the developer chooses to forget the saved key
- **THEN** the app deletes it, and the next run asks again
