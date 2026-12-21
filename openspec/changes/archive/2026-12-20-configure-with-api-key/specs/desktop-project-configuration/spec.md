## MODIFIED Requirements

### Requirement: Offer Claude Code configuration
When Claude Code is found and supported, the app SHALL offer to configure a project with it when the project has no manifest or its draft has guesses, and SHALL ask for consent before the first run in a project, explaining what the agent can and can't do and that usage is billed to the developer's Anthropic account.

#### Scenario: Claude Code not installed
- **WHEN** Claude Code isn't found
- **THEN** the offer isn't shown, and the project is set up with detection as before

## ADDED Requirements

### Requirement: The app keeps the API key private
The app SHALL ask for the developer's Anthropic API key, SHALL save it only when the operating system can encrypt it, SHALL never send a saved key to the renderer, and SHALL hand it to the runtime on standard input.

#### Scenario: No saved key
- **WHEN** the developer starts a run without a saved key
- **THEN** the app asks for one, and saves it encrypted if the developer chooses and the operating system can encrypt it

#### Scenario: Forgetting the key
- **WHEN** the developer chooses to forget the saved key
- **THEN** the app deletes it, and the next run asks again
