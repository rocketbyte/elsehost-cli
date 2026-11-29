## ADDED Requirements

### Requirement: Nx projects are found as Nx finds them
Detection SHALL treat every folder with a `project.json` as an Nx project, whether or not the package manager's workspaces include it, SHALL accept a dev server target that an official Nx plugin listed in `nx.json` adds from the project's config file, and SHALL skip projects without a dev server target when `nx.json` lists its plugins.

#### Scenario: Apps excluded from pnpm's workspaces
- **WHEN** `pnpm-workspace.yaml` excludes `apps/**` and apps there have `project.json` files with serve targets
- **THEN** detection drafts those apps

#### Scenario: A Vite app's inferred target
- **WHEN** `nx.json` lists `@nx/vite/plugin` and an app has `vite.config.ts` but no serve target in `project.json`
- **THEN** detection drafts its serve target without marking it as a guess

### Requirement: Apps in one sandbox listen on different ports
When drafted apps that share a sandbox use the same container port, detection SHALL move the ones it can (through `PORT`, or a `--port` argument for Nx dev servers) to free ports, and SHALL flag the ones it can't.

#### Scenario: Two APIs on port 3000
- **WHEN** two apps in one sandbox both default to port 3000 through `PORT`
- **THEN** the second listens on another port, set with `PORT`, with a note
