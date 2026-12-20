## Why

The CLI and project file were renamed to `eh` and `elsehost`, but new
project files are written as `elsehost.yml` while `.yaml` is the extension
the YAML project recommends, and each project still keeps its generated
files and state in `.offload/`. Developers see `.offload/` next to
`elsehost.yaml` and wonder whether two products are involved.

## What Changes

- New project files are written as `elsehost.yaml`. `elsehost.yml`,
  `offload.yml` and `offload.yaml` are still read, so no existing project
  changes.
- Each project's folder for generated files and this computer's state is
  `.elsehost/`. A project with `.offload/` has it renamed the next time a
  command opens it while it isn't running; a running project keeps using
  `.offload/` until it stops, because its sync sessions and server scripts
  depend on it.
- On the server, the first start after the rename moves the old folder's
  package caches and tools (`home`, `bin`) into `.elsehost/` and removes
  the rest. Until then, sync ignores the old folder.
- Elsehost (desktop) reads the activity log and watches files in whichever
  folder the project has.

Unchanged: the user data folder `~/.offload`, container labels, agent and
bundle names.

## Impact

- `pkg/project`, `proprietary/pkg/stack`, `proprietary/pkg/autoconfig`,
  `proprietary/cmd/offloadcli`, docs.
- Elsehost (desktop): project file name, activity log and file watching.
