## ADDED Requirements

### Requirement: Offer Claude Code configuration
When Claude Code is found and supported, the app SHALL offer to configure a project with it when the project has no manifest or its draft has guesses, and SHALL ask for consent before the first run in a project, explaining what the agent can and can't do and that it uses the developer's Claude plan.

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
