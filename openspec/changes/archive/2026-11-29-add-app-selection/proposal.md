## Why

In large Nx monorepos, detection found only the projects that the package
manager's workspaces list, so most apps were missing (Nx finds projects by
their `project.json`, and workspaces often exclude apps). Apps that shared
a sandbox could also collide on one port. And a project with many apps
always started all of them: developers couldn't choose the apps they work
on, the environment (such as an Nx configuration), or turn single apps on
and off while the project runs.

## What Changes

- Detection finds every Nx project with a `project.json`, whatever the
  package manager's workspaces say, confirms targets that official Nx
  plugins add (from `nx.json` and the config file), skips projects without
  a dev server target, and reads serve targets' configurations.
- Apps that share a sandbox get different container ports (through `PORT`
  or a `--port` argument).
- `offload.yml` gains `environments`, passed to script services as
  `$OFFLOAD_ENVIRONMENT`; Nx apps run with
  `--configuration=$OFFLOAD_ENVIRONMENT`. Service and process names must be
  unique across both.
- Each computer keeps its own choice of what runs and the environment
  (`.offload/selection.json`): `offload select`, `offload up --only/--all/--env`.
- `offload start`, `offload stop`, and `offload status` control single
  services and apps while the project runs, through Compose and
  process-compose's control socket.
- The desktop app lists every app with a checkbox and an environment
  picker before starting, and on/off switches with live state while it
  runs.
- The configuration agent includes every app and declares environments.

## Impact

- Code: `proprietary/pkg/detect`, `proprietary/pkg/manifest`,
  `proprietary/pkg/stack`, `proprietary/pkg/autoconfig`,
  `proprietary/cmd/offloadcli`, `proprietary/pkg/configure/agent.md`, docs;
  the desktop app's setup card.
- Manifests whose process and service names collide must rename one.
