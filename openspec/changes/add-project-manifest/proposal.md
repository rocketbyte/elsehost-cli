# Proposal

## Why

Automatic detection (shipped in #8) decides how to run a project again on every
`offload up`, and `offload.config.yml` can only patch those decisions. When
detection is wrong or incomplete, developers can't fix it: there is no way to
say "run this script", "build this Dockerfile", "start these first", or "run
this before starting". Detection should help developers get started, and the
project configuration should be theirs.

## What Changes

- **BREAKING** (unreleased behavior): `offload.yml` at the project root becomes
  the developer-owned **project manifest**: the single, committed source of
  truth for how a project runs. `offload.config.yml` is removed.
- The manifest declares **services**, each run in one of three modes:
  - **script**: a command run in a toolchain container with the project
    mounted (for example `pnpm dev` in `node:22`), exposed through its ports;
  - **image**: a ready-made container image (for example `postgres:17`);
  - **build**: an image built from a Dockerfile.
  Services can declare ports, environment, env files, volumes, health checks,
  dependencies (`depends_on`), one-off tasks (`once`), install steps that rerun
  when dependency files change, and per-start setup commands (`before`).
- The manifest declares **lifecycle hooks** (`before_start`, `after_start`,
  `before_stop`, `after_stop`) that run on the server (default) or on this
  computer.
- The manifest can instead point at a **Compose file** (`compose:`), keeping
  hooks and sync settings in the manifest.
- **Detection only scaffolds**: when a project has no manifest, `offload init`
  (and the first `offload up`, or adding the project in the desktop app) writes
  one from what it detects, with comments and `TODO(offload)` notes wherever
  it guessed. After that, detection never runs or rewrites the file on its own.
- Generated files (the Compose file, entrypoint, hook scripts, and the sync
  session file) move into `.offload/`, are rebuilt from the manifest on every
  start, and are never edited by hand. The server a project runs on is chosen
  per computer and isn't stored in the manifest.
- Existing `offload.yml` files in the session format keep working unchanged.
- The desktop app shows the manifest's services and hooks, creates the
  manifest when adding a project, reports manifest errors with their location,
  and opens the file for editing instead of editing settings itself.

## Capabilities

### New Capabilities

- `project-manifest`: the `offload.yml` schema, validation, and the meaning of
  each field.
- `project-scaffolding`: creating a manifest from detection, with reported
  steps and marked guesses, without overwriting developer files.
- `service-execution`: how services in each mode run on the server (script
  wrapping, install steps, users and privileges, ports, dependencies).
- `project-lifecycle`: `offload up` and `offload down`: hook order, server
  selection, generated files, and compatibility with session-format files.
- `desktop-project-configuration`: how the desktop app presents, creates, and
  opens the manifest.

### Modified Capabilities

None (no specs exist yet).

## Impact

- Runtime: new `proprietary/pkg/manifest`; `pkg/detect` returns a manifest
  instead of a report; Compose generation moves to a package driven by the
  manifest; `pkg/autoconfig` gains hooks; `up`, `down`, `init`, `detect`, and
  `eject` change; `--json` output gains `manifest` (fields stay additive with
  respect to runtime 0.19).
- Desktop: the "How it runs" card becomes a manifest view; the
  `offload.config.yml` editing API is replaced by create/open actions.
- Docs: `proprietary/docs/running-projects.md` is rewritten around the
  manifest.
- No new dependencies.
