# Running projects

`offload up <server>` runs the project in the current folder on a server,
syncs your changes to it, and forwards its ports to `localhost`. This page
describes how Offload decides what to run and how to steer it.

## How Offload chooses what to run

1. **A Compose file** (`compose.yaml`, `docker-compose.yml`, ...) in the
   project folder is used as it is.
2. **Otherwise, Offload detects the project** and runs each app in its own
   container, described in a generated `.offload/compose.yaml`.

Run `offload detect` to see what Offload finds and why, without writing or
starting anything. `offload detect --compose` also prints the generated
Compose file, and `offload detect --json` prints the same in a
machine-readable form.

### What detection recognizes

| Kind | Recognized by | Runs |
| --- | --- | --- |
| Nx | `nx.json`, `project.json` | Each application's `serve` (or `dev`) target, from the workspace root |
| Turborepo | `turbo.json` | Each app's dev task through `turbo run --filter`, so its dependencies build first |
| npm, pnpm, Yarn, Bun, Lerna workspaces | `workspaces`, `pnpm-workspace.yaml`, `lerna.json` | Each package with a `dev` or `start` script |
| Node.js | `package.json` | The `dev` (or `start`) script, with the lockfile's package manager and the `.nvmrc`, `.node-version`, `.tool-versions`, or `engines` version |
| Python | `requirements.txt`, `pyproject.toml`, `Pipfile` | Django, FastAPI, Flask, or `main.py`, with pip, uv, Poetry, or Pipenv |
| Go | `go.mod` | `go run` of `main.go` or a `cmd/*` command (Air if `.air.toml` exists) |
| Ruby | `Gemfile` | Rails or Rack |
| Rust | `Cargo.toml` | `cargo run` |
| Anything else | `Dockerfile` | The image it builds |

Projects with apps in subfolders (such as `frontend/` and `backend/`) get one
container per app. A dev container (`.devcontainer/devcontainer.json`) that
names an image provides the image, port, and environment.

Frameworks' dev servers are started so that they're reachable from outside
their container (for example `--host 0.0.0.0`). Ports come from scripts,
framework config files, `PORT` in `.env`, or framework defaults; when a port
is a guess, Offload says so. If a port is already taken on your computer or
the server, the app opens at the next free one.

### Databases and caches

PostgreSQL, MySQL, Redis, and MongoDB are started next to the apps that use
them, based on their dependencies (including Prisma schemas) or on a
connection URL such as `DATABASE_URL` in `.env`:

- A URL that points at `localhost` keeps its credentials and database name;
  apps get the same URL with the host changed to the service. Your `.env`
  files aren't modified (container variables take precedence over `.env`).
- A URL that points at another host (a hosted database) is left alone, and
  no local service is started.
- Data lives in a Docker volume on the server and survives restarts.

## Customizing with offload.config.yml

Run `offload init` to create `offload.config.yml` with everything detection
found, then edit it. Commit it so that everyone runs the project the same
way. Anything not listed is still detected.

```yaml
version: 1
source: auto          # auto (Compose file if present), compose, or detect
detect: true          # false: run only the apps listed below

apps:
  web:                # a detected app, by name
    port: 5173        # the port the app listens on in its container
    localPort: 8080   # open it at localhost:8080
    env:
      VITE_API_URL: http://localhost:3001
  api:
    command: pnpm run dev:api
    uses: [postgres]  # wait for these services and get their URLs
  storybook:
    enabled: false    # don't run a detected app
  worker:             # a new app
    path: apps/worker
    image: node:22-bookworm
    install: pnpm install
    command: pnpm run worker

services:
  postgres:
    image: postgres:16
    localPort: 15432  # reach it from database tools on this computer
  redis:
    enabled: false

ignore:
  - /apps/web/public/uploads
```

App fields: `enabled`, `path`, `image` or `dockerfile`, `workingDir`,
`install` (an empty string skips installing), `command`, `port`,
`localPort`, `env`, and `uses`. Service fields: `enabled`, `kind`
(`postgres`, `mysql`, `redis`, or `mongo`; required for new services),
`image`, and `localPort`. Unknown fields are errors, so typos don't go
unnoticed.

## Taking over with eject

`offload eject` writes the current setup as a `compose.yaml` and
`docker/dev-entrypoint.sh` that you own. From then on, `offload up` uses
`compose.yaml`, and you can change anything Docker Compose supports.

## What's generated, and how it's secured

- `.offload/compose.yaml` and `.offload/entrypoint.sh` are rewritten on every
  `offload up`. If you edit the Compose file by hand (removing its
  `# offload:generated` line), Offload stops updating it.
- `offload.yml` generated from detection carries a `# offload:managed` line
  and is kept up to date. Delete that line to maintain it yourself.
- `.offload/home` is the containers' home folder: package manager caches and
  tools. It stays on the server and isn't synced. Dependencies
  (`node_modules`, `.venv`, `vendor/bundle`, `target`) stay on the server too,
  and are reinstalled only when the files that declare them change.

Containers are set up for development with safe defaults:

- Ports are published only on the server's loopback interface. They're
  reachable from your computer through Offload's SSH forwarding, not from the
  network.
- Commands run as the owner of the project folder on the server, not as
  root, so files they create belong to you. Containers start with only the
  capabilities needed to switch to that user, and privilege escalation is
  disabled.
- Databases are reachable only from the project's own containers unless you
  set a `localPort`. Their credentials come from your `.env` or are
  development defaults, and detection output lists only the variable names,
  never their values.
- Images are official images pinned to a major version, so rebuilds are
  predictable.
