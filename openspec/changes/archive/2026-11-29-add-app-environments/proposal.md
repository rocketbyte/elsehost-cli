## Why

Environments were one global name passed to every app as
`--configuration=$OFFLOAD_ENVIRONMENT`. In real Nx monorepos, apps support
different environments: APIs have Nx configurations (development,
production), while Vite apps whose targets Nx infers choose settings with
mode files (`.env.test`, `.env.prod`). Choosing an environment one app
lacked made Nx fail on the server, and Vite modes weren't detected at all.

## What Changes

- Processes and script services in `offload.yml` list the environments
  they support, with the arguments their command takes in each
  (`environments: {test: --configuration=test}`). In other environments
  the command runs its own default, and Offload warns before starting.
- Detection reads environments as Nx and Vite define them: serve target
  configurations (`--configuration=<name>`), and Vite mode files
  (`--mode=<mode>`, under common names such as production for `.env.prod`).
- `offload select` and the desktop app show which apps lack the chosen
  environment, and the arguments each app runs with.
- The configuration agent follows Nx's model for projects, targets,
  dependencies, environments, and ports.

## Impact

- Code: `proprietary/pkg/manifest`, `proprietary/pkg/stack`,
  `proprietary/pkg/detect`, `proprietary/cmd/offloadcli`,
  `proprietary/pkg/configure/agent.md`, docs, and the desktop setup card.
- Manifests that pass `$OFFLOAD_ENVIRONMENT` themselves keep working.
