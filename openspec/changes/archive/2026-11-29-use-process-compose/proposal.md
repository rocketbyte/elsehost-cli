## Why

Sandboxes supervised their processes with a shell script written for
Offload. It worked, but it reimplemented what established supervisors
already do and test (process groups, restarts, shutdown timeouts), and it
depended on shell and `setsid` differences between images. Turborepo and Nx
sandboxes also started every app with its own task-runner run, so apps that
start together could build the same libraries at the same time, into the
same folders. And when apps asked for different Node.js versions, the
sandbox used the newest instead of the one the workspace declares.

## What Changes

- Services with processes run them under process-compose (Apache-2.0), a
  supervisor built for development environments. Offload generates its
  configuration in `.offload/processes/`, with commands passed through as
  written (no `$` expansion or templates) and a restart whenever a process
  exits, and installs a pinned, checksum-verified release on the server
  through `.offload/tools.sh` into `.offload/bin`, which isn't synced.
- Turborepo and Nx sandboxes run the tasks that the apps' dev tasks depend
  on once, in `before`, and start each app without them (`--only`,
  `--excludeTaskDependencies`). Long-running dependencies are left in place
  and marked.
- A sandbox uses the Node.js version that the workspace root declares when
  its apps ask for different ones.
- Services with processes can't be ejected yet.

## Impact

- `proprietary/pkg/stack`, `proprietary/pkg/autoconfig` (a setup script
  before services start), `proprietary/pkg/detect`, and
  `proprietary/cmd/offloadcli`.
- A process-compose notice in `pkg/mutagen/licenses.go`.
- Restarts wait a fixed 2 seconds instead of backing off.
