# The CLI is eh, and projects use elsehost.yml

## Why

The product is Elsehost, but people install "Elsehost", type `offload`, and
commit `offload.yml`. Two names for one product make people wonder whether
they are two products, and "offload" is a common word that is hard to search
for and to own. The command people type every day should be short and say
which product it belongs to.

## What changes

- **Commands.** The CLI is `eh`, with `elsehost` as its long form. Help,
  errors, hints and docs say `eh`. `offload` keeps working for now and, when
  run in a terminal, says once per run that it is now `eh`.
- **Release bundles** contain one executable, `eh`. The install scripts
  install it and add `elsehost` and `offload` next to it: links on macOS and
  Linux, small `.cmd` launchers on Windows. An existing `offload` that isn't
  the installer's own is left alone, and so is any `eh` or `elsehost` that
  belongs to another program.
- **Project file.** Projects use `elsehost.yml` (or `elsehost.yaml`). `eh
  init` and `eh configure` write `elsehost.yml`. `offload.yml` and
  `offload.yaml` are still read, and messages name the file the project
  actually has. A project with both an `elsehost` and an `offload` file is an
  error, so that nothing runs from the wrong one.
- **Global configuration** is `~/.elsehost.yml`; `~/.offload.yml` is still
  read when the new file doesn't exist.
- **Elsehost (desktop)** runs and installs `eh`, adds `elsehost` and keeps the
  `offload` it installed working, finds a terminal's `eh`, `elsehost` or
  `offload`, and says `eh` and `elsehost.yml` everywhere.

## What doesn't change, on purpose

Running projects, the background service shared by the app and the terminal,
and agents on remote hosts find each other through internal names. Renaming
them safely needs a migration of its own, so these keep their names: the data
folder `~/.offload`, the project state folder `.offload/`, the agent
(`offload-agent`, `offload-agents.tar.gz`), container names and labels,
environment variables set inside containers (`OFFLOAD_*`), the Go module, and
the release repository and bundle file names.

## Impact

- Runtime: root command, build and release bundle, install scripts, manifest
  and project-file lookup, global configuration lookup, user-facing text, docs.
- Elsehost: CLI installation, runtime lookup, runtime fetch script, lock-file
  watching, text.
