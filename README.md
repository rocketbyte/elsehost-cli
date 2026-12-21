# Elsehost CLI

**Run it anywhere. Use it on localhost. Share it with anyone.**

`eh` runs the project in your folder on another machine (a home server, a
spare PC, a cloud VM, or this computer), keeps your files in sync with it, and
brings its ports back to `localhost`. You keep your editor, browser and tools;
the work runs elsewhere. When you want to show it to someone, one command puts
it on the internet over HTTPS.

```sh
eh up devbox        # run this folder's project on the "devbox" SSH host
open http://localhost:3000
eh share 3000       # get a public HTTPS link for it
eh down             # stop it
```

The CLI is the engine of the [Elsehost desktop app](https://github.com/rocketbyte/elsehost-releases),
which runs every action through it. Everything the app does, you can do from a
terminal or a script.

- [Features](#features)
- [How it works](#how-it-works)
- [Requirements](#requirements)
- [Installation](#installation)
- [Quick start](#quick-start)
- [The project file](#the-project-file-elsehostyaml)
- [Commands](#commands)
- [Running on this computer](#running-on-this-computer)
- [Sharing on the internet](#sharing-on-the-internet)
- [Security](#security)
- [Files and folders](#files-and-folders)
- [Upgrading from `offload`](#upgrading-from-offload)
- [Building from source](#building-from-source)
- [Repository layout](#repository-layout)
- [Contributing](#contributing)
- [License and credits](#license-and-credits)


## Features

- **Zero-setup projects.** `eh init` detects how a project runs (Docker
  Compose files, monorepos, Node.js, Python, Go, Ruby, Rust and Dockerfile
  apps, and the databases they use) and writes an `elsehost.yaml` for you to
  check and commit.
- **Any machine you can SSH into.** A server needs only SSH key login and
  Docker. `eh doctor` checks it before anything runs.
- **Feels local.** Edits sync to the server as you save, in both directions,
  and every port opens on `localhost`. Live reload keeps working.
- **This computer too.** `eh up local` runs a project with the Docker on your
  own Mac or Linux machine, the same way it runs on a server.
- **Share on the internet.** `eh share` gives running apps public HTTPS
  addresses through Cloudflare Tunnel: quick links with no account, or stable
  hostnames on your own domain. They keep working on `localhost` too.
- **Run only what you need.** Choose which apps run and in which environment
  with `eh select`, and start or stop single services without restarting the
  rest.
- **Port conflicts handled.** `eh ports` shows what the project opens and moves
  a port that another program already uses, on this computer only.
- **Clean removal.** `eh remove` deletes everything a project created on its
  server: containers, networks, volumes, built images and files.
- **Agent-friendly.** `eh configure` asks Claude Code, with your own
  Anthropic API key, to propose an `elsehost.yaml`, read-only, and
  `eh mcp project` gives any MCP client read-only tools for the project.
  Most commands also print `--json`.
- **Secure by default.** Ports are published only on the server's loopback
  interface, script services run without root, and tokens never appear in
  command lines, logs or JSON output. See [Security](#security).


## How it works

```
  This computer                                   Server (SSH) or "local"
  ┌──────────────────────────┐                    ┌──────────────────────────────┐
  │ your editor and browser  │    file sync       │ ~/offload/<project>          │
  │ project folder ◄─────────┼────────────────────┼─► synced copy                │
  │                          │                    │                              │
  │ localhost:3000 ◄─────────┼── port forwarding ─┼── Docker Compose services    │
  │                          │     (over SSH)     │   (on 127.0.0.1 only)        │
  │ eh ─► Elsehost daemon    │                    │   Cloudflare connector ──────┼──► https://…
  └──────────────────────────┘                    └──────────────────────────────┘
```

1. `eh up` reads `elsehost.yaml` and generates the files that run it: a
   hardened Compose file, an entrypoint for script services, and hook scripts.
2. A background daemon on this computer opens a sync session and port
   forwards to the server over SSH, and reconnects them when the connection
   drops.
3. The services start on the server with Docker Compose. Their ports reach
   `localhost` through the forwards.
4. `eh share` adds a Cloudflare Tunnel connector next to the services, so the
   server never needs an open inbound port.

File sync and forwarding come from [Mutagen](https://github.com/mutagen-io/mutagen),
the engine this CLI is built on (see [License and credits](#license-and-credits)).


## Requirements

**This computer**

- macOS, Linux or Windows, on x86-64 or Arm64.
- An OpenSSH client, with key-based login to your servers.
- To run projects on this computer (`eh up local`): macOS or Linux, with
  Docker and Docker Compose.

**A server**

- Reachable over SSH with a key, without password or other prompts. A host
  alias from `~/.ssh/config` and `user@host` both work.
- Docker and the Docker Compose plugin, usable without `sudo`.
- Enough disk space for the project's images and files.

`eh doctor <server>` checks all of this and says how to fix what's missing.


## Installation

**macOS and Linux**

```sh
curl -fsSL https://github.com/rocketbyte/offload-releases/releases/latest/download/install.sh | sh
```

**Windows (PowerShell)**

```powershell
powershell -ExecutionPolicy Bypass -c "irm https://github.com/rocketbyte/offload-releases/releases/latest/download/install.ps1 | iex"
```

The script checks the download against the release's `SHA256SUMS`, keeps each
version side by side, and installs three names for the same program: `eh`,
`elsehost`, and `offload` (the name before the rename). If another program
already uses `eh` or `elsehost`, it's left alone and the script says so. On
macOS and Linux the commands go to `~/.local/bin`; add it to your `PATH` if
it isn't there.

| Variable | Default | Meaning |
| --- | --- | --- |
| `ELSEHOST_VERSION` | latest | The version to install, such as `0.26.0` |
| `ELSEHOST_BIN_DIR` | `~/.local/bin` | Where the commands go |
| `ELSEHOST_INSTALL_DIR` | `~/.local/share/offload` | Where the versions are kept |

The Elsehost desktop app bundles the CLI and can install it for you from
**Settings → Command line**.

Check the installation with:

```sh
eh version
```


## Quick start

```sh
cd my-project
eh doctor devbox        # check that the server is ready
eh init                 # detect the project and create elsehost.yaml
$EDITOR elsehost.yaml   # check the lines marked TODO(elsehost)
eh up devbox            # sync, start, and forward the ports
eh status               # see what's running
eh down                 # stop it; files stay on the server for a fast restart
eh remove               # delete everything it created on the server
```

`eh up` creates `elsehost.yaml` when it's missing. After that, Elsehost never
changes the file: what's in it is what runs. The server is remembered on each
computer, so later runs need only `eh up`, and teammates can use their own
servers with the same file.

Use `eh up --dry-run devbox` to see the plan and run the checks without
changing anything.


## The project file: `elsehost.yaml`

`elsehost.yaml` describes how the project runs. You own it, edit it and commit
it.

```yaml
version: 1
name: shop                    # optional; defaults to the folder name

hooks:
  before_start:
    - ./scripts/migrate.sh    # runs on the server
    - local: npm run codegen  # runs on this computer

sync:
  ignore: [/uploads]          # in addition to node_modules, build output, ...

services:
  web:                        # a script, run in a container: no Dockerfile needed
    image: node:22-bookworm
    working_dir: apps/web
    install: pnpm install
    script: pnpm dev --host 0.0.0.0
    ports: ["3000"]
    depends_on: [db]

  api:                        # an image built from a Dockerfile
    build: {context: api, dockerfile: Dockerfile.dev}
    ports: ["8080:8000"]      # container port 8000 opens at localhost:8080

  db:                         # a ready-made image
    image: postgres:17
    env: {POSTGRES_PASSWORD: app}
    volumes: ["db-data:/var/lib/postgresql/data"]
    healthcheck: pg_isready -U postgres
```

Services can also run several processes side by side, use environments, set
resource limits, connect to each other only when both run, and use private
package registries. A project can point at an existing Compose file instead,
or turn its services into one with `eh eject`. Unknown fields and invalid
values are errors, reported with their line.

The full reference, with every field, hooks, environments, ports and what
detection recognizes, is in [Running projects](proprietary/docs/running-projects.md).


## Commands

`eh <command> --help` shows each command's options and examples.

**Projects**

| Command | What it does |
| --- | --- |
| `eh init` | Detect the project and create `elsehost.yaml` |
| `eh detect` | Show the `elsehost.yaml` Elsehost would create, without writing it |
| `eh up [<server>]` | Sync the project to the server, start it, and forward its ports |
| `eh down` | Stop the project; its files stay on the server |
| `eh start` / `eh stop` | Start or stop single services or apps of the running project |
| `eh status` | Show which services and apps are running |
| `eh select` | Choose which apps run on this computer, and the environment |
| `eh ports` | Show the project's ports, and move ones that are taken |
| `eh remove [<server>]` | Delete everything the project created on its server (lists it and asks first) |
| `eh eject` | Turn `elsehost.yaml`'s services into a Compose file you maintain |

**Servers**

| Command | What it does |
| --- | --- |
| `eh doctor [<server>]` | Check SSH, Docker, Compose, image pulls, disk space, and the project's ports |
| `eh inspect <server>` | Show a server's specs, resource usage, and containers |
| `eh reconnect` | Reconnect to a server, such as after its SSH configuration changes |

**Sharing**

| Command | What it does |
| --- | --- |
| `eh share <port\|app>` | Share a running port on the internet (`--all` for every port) |
| `eh share list` | List the project's shares and their addresses |
| `eh share stop <port>` | Stop sharing a port (`--all` for every port) |
| `eh share metrics` | Show requests, response codes, errors, connections and uptime per connector |
| `eh share domains` | List the domains a Cloudflare API token can share on |

**Agents**

| Command | What it does |
| --- | --- |
| `eh configure` | Ask your Claude Code, with your Anthropic API key, to propose an `elsehost.yaml`, read-only, for you to review and apply |
| `eh mcp project` | Serve read-only tools for the project's `elsehost.yaml` to MCP clients, over stdio |

**Daemon and sessions**

| Command | What it does |
| --- | --- |
| `eh daemon start` / `stop` | Start or stop the background daemon (other commands start it when needed) |
| `eh daemon register` / `unregister` | Start the daemon on login, or stop doing so (experimental) |
| `eh sync …` | Create and manage file synchronization sessions directly |
| `eh forward …` | Create and manage network forwarding sessions directly |
| `eh project …` | Run sessions from a session-format project file (experimental) |
| `eh version` / `eh legal` | Show the version, or the licenses of the software included |

Commands that report something accept `--json` for scripts, such as
`eh up --dry-run --json`, `eh doctor --json`, `eh status --json` and
`eh share list --json`.


## Running on this computer

The server name `local` is this computer. `eh up local` runs the project with
the Docker on this machine (macOS or Linux), the same way it runs on a server
but without SSH: the project is synced to `~/offload/<name>`, and its ports are
published on `127.0.0.1` directly.

```sh
eh doctor local
eh up local
```

Everything else works the same, including `share`. Use it to try a project
before moving it to a server, or to share a demo from your laptop.


## Sharing on the internet

`eh share` makes the running project's ports reachable over HTTPS through
[Cloudflare Tunnel](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/),
for demos, teammates, phones and webhooks. The ports stay on `localhost` too,
and the server never opens an inbound port.

**Quick links** need no account. Each port gets a temporary
`*.trycloudflare.com` address, which changes when the share restarts.
Cloudflare meant them for testing: they allow 200 requests in flight and
don't support Server-Sent Events.

```sh
eh share 3000
eh share --all
```

**Custom domains** give stable addresses on a domain in your Cloudflare
account, set up the way Cloudflare recommends: one tunnel and one connector
per project, with a hostname per port (by default `<app>-<project>.<domain>`).
Elsehost creates the tunnel, its routes and DNS records, and removes them when
sharing stops. It never changes DNS records it didn't create. Create an API
token with *Account · Cloudflare Tunnel · Edit*, *Zone · DNS · Edit* and
*Zone · Zone · Read*, then:

```sh
eh share --all --domain example.com --api-token-file ~/cf-token
eh share web --domain example.com --hostname demo --api-token-file ~/cf-token
```

You can also use a tunnel you made in the Cloudflare dashboard, with its
tunnel token (`--token-file`), and route its hostnames there.

Anyone with a link can open the app, so share only what you mean to, and stop
sharing when you're done. To restrict who can open a custom domain, put it
behind [Cloudflare Access](https://developers.cloudflare.com/cloudflare-one/policies/access/).
Apps that build links or redirects from the address they're opened at can
receive the public address instead of `localhost` with `--keep-host`.


## Security

- **Nothing is exposed by accident.** Services publish ports only on the
  server's loopback interface and reach this computer through SSH, so other
  machines on the server's network can't connect. Databases are reachable
  only by the project's services unless you give them `ports`.
- **Least privilege.** Script services run as the owner of the project folder,
  not root, with every capability dropped except what they need. Privilege
  escalation is disabled for every service.
- **Tokens stay secret.** Cloudflare tokens are read from files or standard
  input, never from arguments, and never appear in logs or JSON output.
- **Hardened connectors.** Cloudflare connectors run read-only and as
  non-root, with their metrics on `127.0.0.1` only and their token in a file
  only the owner can read.
- **Your SSH, your keys.** Elsehost uses your OpenSSH client and
  configuration, and never stores SSH passwords or keys.
- **Verified installs.** The install scripts check every download against the
  release's checksums.

To report a security problem, use the
[private reporting form](https://github.com/rocketbyte/elsehost-releases/security/advisories/new)
instead of a public issue. See [SECURITY.md](SECURITY.md).


## Files and folders

| Path | What it holds |
| --- | --- |
| `elsehost.yaml` | The project file. Commit it. |
| `.elsehost/` | Generated files and this computer's choices (server, selection, moved ports). It ignores itself, so it's never committed. |
| `~/offload/<project>` on the server | The synced project, its caches and its generated files |
| `~/.offload/` | The daemon, its sessions and its logs, on this computer |
| `~/.elsehost.yml` | Optional global defaults for sync and forwarding |

`eh up` rewrites the files in `.elsehost/` on every start; don't edit them.
[Running projects](proprietary/docs/running-projects.md#whats-generated-and-how-its-secured)
lists each one.


## Upgrading from `offload`

The CLI used to be called `offload`. Nothing needs to change:

- `offload` still runs the same program. In a terminal, it prints a one-line
  note about the new name.
- `offload.yml` and `offload.yaml` are still read. Rename the file when
  convenient: `git mv offload.yml elsehost.yaml`. A folder with both is an
  error, so there's never a doubt about which one runs.
- A project's `.offload/` folder is renamed to `.elsehost/` on its own, the
  next time a command runs while the project is stopped. A running project
  keeps using it until it stops.
- `OFFLOAD_*` install variables still work alongside `ELSEHOST_*`.


## Building from source

You need Go (the version in [`go.mod`](go.mod)). The CLI ships with agent
binaries for the platforms it connects to, so build it with the build script
rather than `go install`:

```sh
go run scripts/build.go --mode=local   # this platform only
build/eh version
```

Run the tests with:

```sh
go test -p 1 ./pkg/... ./proprietary/...
```

Tests that use the daemon need its lock. If an Elsehost daemon is running, set
`MUTAGEN_DATA_DIRECTORY` to an empty folder for the test run. See
[BUILDING.md](BUILDING.md) for release builds, cross-compiling and signing.


## Repository layout

| Path | Contents |
| --- | --- |
| `cmd/offload` | The `eh` command |
| `cmd/offload-agent` | The agent that runs on servers for sync and forwarding |
| `pkg/` | The sync and forwarding engine, its daemon and services (MIT) |
| `proprietary/` | Elsehost's own code: the project file, detection, generation, servers, sharing and the project commands |
| `proprietary/docs/` | The user guide, [Running projects](proprietary/docs/running-projects.md) |
| `openspec/` | Specifications and change proposals |
| `scripts/` | The build script, CI helpers and the install scripts |


## Contributing

Each commit needs a [Developer Certificate of Origin](DCO) sign-off
(`git commit -s`). See [CONTRIBUTING.md](CONTRIBUTING.md) for the guidelines
and [AGENTS.md](AGENTS.md) for working on this repository with coding agents.
Changes to how the CLI behaves start with an OpenSpec proposal in
`openspec/changes/`.

Elsehost uses [semantic versioning](https://semver.org/). Until 1.0, a minor
release can change behavior. Old names and file formats keep working for
several releases, with a notice, before they're removed.


## License and credits

- Code outside `proprietary/` is available under the MIT License; see
  [LICENSE](LICENSE). Some of it comes from other projects under their own
  non-copyleft licenses, noted at the top of those files.
- Code in `proprietary/` belongs to RotByte SRL and isn't covered by the MIT
  License; see [proprietary/LICENSE](proprietary/LICENSE).

Elsehost CLI is built on [Mutagen](https://github.com/mutagen-io/mutagen), the
open-source file synchronization and network forwarding tool created by Jacob
Howard and now maintained by Docker, used under the MIT License. Thank you to
its authors and contributors. Elsehost isn't affiliated with or endorsed by
the Mutagen project or Docker.

Copyright © 2026 RotByte SRL.
