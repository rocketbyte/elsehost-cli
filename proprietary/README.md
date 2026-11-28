# Proprietary Offload Code

Code in this directory is proprietary to RocketByte (see `LICENSE`). It
builds on the MIT-licensed runtime in the rest of this repository but is not
covered by that license.

- `pkg/compose` reads the parts of Docker Compose files that Offload needs:
  published ports, bind mounts, and named volumes.
- `pkg/autoconfig` turns a Compose project into an `offload.yml` project
  file (sync session, port forwards, and lifecycle hooks).
- `pkg/doctor` checks that a server and the local machine are ready to run
  a project.
- `cmd/offloadcli` provides the `offload up`, `offload down`, and
  `offload doctor` commands.

Keep these packages free of CLI concerns where possible so that the desktop
app can reuse them directly.
