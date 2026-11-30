## Why

Running a real monorepo needed shell logic in `offload.yml`: every
backend's command exported its environment's variables, each process `cd`'d
into its folder and set its port, and a shell function checked which apps
ran to point an app at a local API instead of a shared one, a choice that
only applied when the project started. Port ownership was guessed from
commands, one container could use the whole server, and Nx Node.js apps all
opened a debugger on the same port. Agents could only reach Offload's tools
inside `offload configure`. And nothing removed what a project left on the
server: stopping kept its folder, volumes, and built images, and removing
it in the app only forgot it.

## What Changes

- `environments` can map each environment to settings, with the `env` that
  script services and apps get in it.
- Processes take their own `working_dir`, `env`, `ports`, `uses`, and
  `healthcheck`; script services take `uses`; every service takes
  `resources` (`cpus`, `memory`).
- `uses` sets variables only when another service or app runs. It follows
  `offload start` and `offload stop`: running containers learn what runs,
  and the apps that use what changed restart.
- An app's settings apply in layers: its service's `env`, its environment's
  `env`, its own `env`, then what it uses.
- Detection drafts processes with these fields instead of shell, and turns
  off the debugger of Nx Node.js apps.
- `offload mcp project` serves read-only tools to any MCP client: the guide
  and schema, detection, validation, the selection, and status.
- `offload remove` deletes everything a project created on its server
  (containers, networks, volumes, built images, its folder, and registry
  logins), found by the Compose project label; the desktop app's Remove
  uses it.
- Generated files are written and cleaned up from one list.

## Impact

- `proprietary/pkg/manifest`, `stack`, `detect`, `configure`, and
  `proprietary/cmd/offloadcli`; the guide, the JSON Schema, and the
  configure agent's instructions.
- Existing `offload.yml` files keep working unchanged. Ejecting refuses
  environments with `env` and `uses`, which Compose files can't express.
