## MODIFIED Requirements

### Requirement: Sandbox contents
A drafted sandbox SHALL install once, run library builds in `before`, use the image version that the workspace root declares when its apps ask for different ones (or else the newest), run each app as a process from its folder with the settings that differ between apps, and declare the union of its apps' ports and supporting services. Guesses about its apps SHALL be marked on the sandbox's matching fields.

#### Scenario: Different versions
- **WHEN** one app asks for Node.js 22 and another for 24, and the workspace root's `.nvmrc` says 22
- **THEN** the sandbox uses Node.js 22 and its image is marked as a guess

#### Scenario: Guesses follow the apps
- **WHEN** an app's port is a guess and the app moves into a sandbox
- **THEN** the guess is marked on that port's line in the sandbox

## ADDED Requirements

### Requirement: Task-runner dependencies run once
In a Turborepo or Nx sandbox, the tasks that the apps' dev tasks depend on SHALL run once in `before`, in one task-runner run for every app, and each app SHALL start without them. Dependencies that can't run ahead of an app (long-running ones, or ones Offload can't read) SHALL be left to the app and marked as a guess.

#### Scenario: Libraries built once
- **WHEN** two Turborepo apps' `dev` tasks depend on `^build`
- **THEN** `before` runs `turbo run build` for both apps' dependencies, and each app runs `turbo run dev --only`

#### Scenario: Long-running dependency
- **WHEN** an app's `dev` task depends on `^dev`
- **THEN** the app keeps running it, and the draft marks it
