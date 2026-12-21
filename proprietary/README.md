# Proprietary Elsehost Code

Code in this directory is proprietary to RotByte SRL (see `LICENSE`). It
builds on the MIT-licensed runtime in the rest of this repository but is not
covered by that license.

- `pkg/manifest` defines `elsehost.yaml`, the project manifest: its schema,
  strict parsing with line-numbered problems, validation, and writing.
- `pkg/detect` works out how a project runs (Compose files, monorepos,
  Node.js, Python, Go, Ruby, Rust, and Dockerfile apps, plus the databases
  they use) and drafts a manifest from it, marking guesses.
- `pkg/stack` turns a manifest into the files that run it: a hardened
  Compose file that wraps scripts in containers, their entrypoint, and hook
  scripts.
- `pkg/compose` reads the parts of Docker Compose files that Elsehost needs:
  published ports, bind mounts, and named volumes.
- `pkg/autoconfig` turns a Compose project and its hooks into a
  session-format project file (sync session, port forwards, and lifecycle
  commands).
- `pkg/doctor` checks that a server and the local machine are ready to run
  a project.
- `pkg/remote` runs scripts on a server over SSH, or on this computer for
  the server `local`, and opens connections to the server's ports.
- `pkg/cloudflare` is a small client for Cloudflare's API: zones, tunnels and
  their configuration, and DNS records.
- `pkg/share` shares running apps on the internet: it runs hardened
  Cloudflare Tunnel connectors next to them (one per quick link, one per
  project for a custom domain), sets up a project's tunnel, routes, and DNS
  records through the API, finds the shares' addresses, and reads their
  metrics.
- `cmd/offloadcli` provides the `eh up`, `down`, `doctor`, `inspect`,
  `detect`, `init`, `eject`, and `share` commands.

See `docs/running-projects.md` for the manifest reference and how detection
works.

Keep these packages free of CLI concerns where possible so that the desktop
app can reuse them directly.
