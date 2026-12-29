# Running projects

`eh up <server>` runs the project in the current folder on a server
(or on this computer, with `local`), syncs your changes to it, and forwards
its ports to `localhost`. `eh share` puts them on the internet too. How the
project runs is described in `elsehost.yaml`, the project manifest: a file you
own, edit, and commit.

## Commands

The CLI is `eh`. It's also installed as `elsehost`, for scripts that read
better with the full name, and as `offload`, its name before the rename,
so existing scripts keep working. All three are the same program.

Projects created before the rename have `offload.yml` instead of
`elsehost.yaml`. It's still read; rename it when convenient
(`git mv offload.yml elsehost.yaml`). A folder with both is an error, so
there's never a doubt about which one runs. Their `.offload/` folder is
renamed to `.elsehost/` on its own, the next time a command runs while the
project is stopped; if `.offload/` is in your `.gitignore`, `.elsehost/`
needs no entry, because it ignores itself.

## Quick start

```sh
eh init          # detect the project and create elsehost.yaml
$EDITOR elsehost.yaml   # check the lines marked TODO(elsehost)
eh up devbox     # run it on the "devbox" SSH host
eh down          # stop it
eh remove        # delete everything it created on the server
```

`eh up` creates `elsehost.yaml` too when it's missing. After that,
Elsehost never changes the file: what's in it is what runs. Run
`eh detect` at any time to compare it with what Elsehost would detect
today.

The server is remembered on each computer (in `.elsehost/`, which isn't
committed), so later runs need only `eh up`, and teammates can use
their own servers with the same manifest.

## The manifest

```yaml
version: 1
name: shop                    # optional; defaults to the folder name

hooks:
  before_start:
    - ./scripts/migrate.sh             # runs on the server
    - local: npm run codegen           # runs on this computer
  after_start: []
  before_stop: [./scripts/backup.sh]
  after_stop: []

sync:
  ignore: [/uploads]          # in addition to node_modules, build output, ...

services:
  web:                        # a script, wrapped in a container
    image: node:22-bookworm
    working_dir: apps/web
    install: pnpm install
    install_watch: [package.json, pnpm-lock.yaml]
    before: [pnpm prisma generate]
    script: pnpm dev --host 0.0.0.0
    ports: ["3000"]
    env: {NODE_ENV: development}
    env_file: [.env]
    depends_on: [db]

  api:                        # an image built from a Dockerfile
    build: {context: api, dockerfile: Dockerfile.dev}
    command: ./serve --watch
    ports: ["8080:8000"]

  db:                         # a ready-made image
    image: postgres:17
    env: {POSTGRES_PASSWORD: app}
    volumes: ["db-data:/var/lib/postgresql/data"]
    healthcheck: pg_isready -U postgres
```

Unknown fields and invalid values are errors, reported with their line, so
typos never go unnoticed.

### Services

Each service runs in one of three ways:

| Mode | Declared with | Runs |
| --- | --- | --- |
| script | `script` and `image` (or `build`) | The command in a container from the image, with the project mounted, so edits apply without rebuilding. No Dockerfile needed. |
| image | `image` | The image as it's defined, such as a database. |
| build | `build` | The image built from a Dockerfile. Code changes need a restart. |

| Field | Applies to | Meaning |
| --- | --- | --- |
| `image` | all | The image: the toolchain a script runs in, or the image to run. |
| `build` | all | A build context (`build: ./api`), or `{context, dockerfile, target, args}`. Paths are relative to the project. |
| `script` | script | The shell command to run. |
| `processes` | script | Instead of `script`: several commands, by name, that run side by side (see [Sandboxes](#sandboxes)). |
| `working_dir` | script | Where commands run, relative to the project (default: the project root). |
| `install` | script | Installs dependencies before the script. It runs on the first start and again only when `install_watch` files or the command change. |
| `install_watch` | script | Files, relative to `working_dir`, whose changes rerun `install`. |
| `before` | script | Commands to run before the script on every start, such as code generation. |
| `user` | script | `owner` (the default: the owner of the project folder on the server) or `root`. |
| `command` | image, build | Overrides the image's command. It's split into words like a Compose command; use `sh -c '...'` for shell syntax. |
| `ports` | all | `"3000"`, or `"8080:3000"` to open container port 3000 at `localhost:8080`. |
| `env` | all | Environment variables. Values are passed literally (no `$` interpolation). |
| `env_file` | all | Env files, relative to the project, read before `env`. They must exist. |
| `volumes` | all | Named volumes (`data:/path`) that keep data across restarts, and project folders (`./config:/etc/app:ro`). |
| `depends_on` | all | Services that must be ready first: one-off tasks must succeed, services with a health check must be healthy, others must have started. |
| `healthcheck` | all | A command that succeeds when the service is ready, or `{test, interval, timeout, retries, start_period}`. Without an `interval`, it runs every 2 seconds until the service is ready, and then every 30 (every 2 with a Docker Engine older than 25). |
| `resources` | all | Limits for the container: `{cpus: 2, memory: 4g}`. A container that needs more memory is restarted. |
| `uses` | script | Variables set only when other apps run too (see [Connecting apps](#connecting-apps)). |
| `once` | all | A one-off task that runs to completion, such as a shared install. |
| `enabled` | all | `false` keeps the service from running. |

Databases read settings such as `POSTGRES_PASSWORD` only when their volume
is first created. To change them later, update the database itself, or stop
the project and remove the volume on the server (`docker volume rm
<project>_<volume>`), which deletes its data.

Docker keeps the last 30 MB of each container's log.

Script services mount the project at `/workspace` and keep caches (package
managers, installed tools) in `.elsehost/home` on the server, which isn't
synced. pnpm and Yarn are provided through Corepack when the image has it,
using the version in `package.json`'s `packageManager` field.

### Sandboxes

Apps that aren't dockerized run the way they do on a developer's computer:
side by side, in one container per toolchain (a sandbox, like a dev
container), rather than in a container each. A workspace installs its
dependencies once, builds its libraries once, and its task runner sees every
app. Apps with their own Dockerfile and databases stay separate services
next to it, and there's no Docker inside the sandbox.

A sandbox is a script service with `processes` instead of `script`. Each
process is an app: a command, or the command with the app's own settings:

```yaml
version: 1
services:
  dev:
    image: node:22-bookworm
    install: pnpm install
    install_watch: [package.json, pnpm-lock.yaml]
    before: [pnpm exec tsc -b packages/core]
    env: {NODE_ENV: development}
    resources: {cpus: 4, memory: 8g}
    processes:
      api:
        command: pnpm run dev
        working_dir: apps/api
        env: {PORT: "3000"}
        ports: ["3000"]
        healthcheck: curl -fs localhost:3000/health
      worker:
        command: pnpm run dev
        working_dir: apps/worker
        env: {PORT: "8081"}
        ports: ["8081"]
      docs: cd apps/docs && pnpm run dev --port 4000
    ports: ["4000"]
    depends_on: [postgres]
  postgres:
    image: postgres:17
```

| Process field | Meaning |
| --- | --- |
| `command` | The shell command to run. |
| `working_dir` | Where it runs, relative to the project (default: the service's `working_dir`). |
| `environments` | Its arguments in each environment (see [Choosing what runs](#choosing-what-runs)). |
| `env` | Variables for this app only. |
| `ports` | The ports it listens on. They open like the service's ports, and only while the app runs. |
| `uses` | Variables set only when other apps run too (see [Connecting apps](#connecting-apps)). |
| `healthcheck` | A command that succeeds once the app is ready; until then `eh status` shows it as starting. |

Apps in a sandbox share its network, so each one listens on its own port.
An app gets its service's `env`, then its environment's `env`, then its
own `env`, then the variables of what it `uses`, each overriding the last.

`install` and `before` run once, from `working_dir`, and then every process
starts under [process-compose](https://github.com/F1bonacc1/process-compose),
a process supervisor built for development environments. Each line of a
process's output is prefixed with its name (`[api] ...`). A process that
exits is restarted on its own after 2 seconds, without stopping the others,
and everything it started stops with it (its whole process group gets
SIGTERM, then SIGKILL after 10 seconds), so its ports are free for the
restart. Stopping the service stops every process the same way. Commands
run with `sh -c` exactly as written: `$VARIABLES` and braces aren't
interpreted before the shell sees them.

Elsehost installs a pinned process-compose release on the server, once per
version, from its GitHub release (the server needs `curl` or `wget` and
access to GitHub), checks it against its SHA-256 checksum, and links it into
the project's `.elsehost/bin`, which isn't synced. process-compose's own log
is kept in `.elsehost/home/.cache/offload` on the server.

In Turborepo and Nx workspaces, the tasks that the apps' dev tasks depend on
(such as `^build`, which builds the libraries they import) run once in
`before`, in one run that sees every app, and each app starts with them
skipped (`turbo run --only`, `nx run --excludeTaskDependencies`), so apps
that start together don't build the same libraries at the same time. Nx
can't run a target for only an app's dependencies, so a `^build` dependency
also builds the apps themselves. Long-running dependencies (such as a
library's watch mode) can't run ahead of the apps, so apps that have them
keep running them, and the draft marks that.

Detection drafts a sandbox for apps that share a toolchain, named `dev`
(or after the language, when there are several). When the apps ask for
different versions, the sandbox uses the one the workspace root declares
(such as its `.nvmrc`), or else the newest, and marks it to check. To run an app in its own
service instead, give it a service with `script`; `eh init
--separate-services` drafts a service per app.

### Choosing what runs

In a project with several apps, each developer chooses which ones run on
their computer, and in which environment. The choice is kept in
`.elsehost/selection.json`, which isn't committed, and `elsehost.yaml` keeps
listing every app.

```sh
eh select                     # show what runs
eh select --only api,web      # run only these
eh select --add worker --env test
eh select --all               # run everything again
eh up --only api              # choose and start at once
```

Names are services, or processes of a sandbox. A chosen process starts its
sandbox, and a chosen service starts the services it depends on (such as a
database). The other processes of a sandbox are ready to start later.

While the project runs, start and stop apps one by one, without restarting
the rest; the choice is updated to match:

```sh
eh status         # what runs, app by app
eh start web      # start an app or a service
eh stop worker    # stop one, and leave the rest running
```

Environments are declared in `elsehost.yaml`, the default first, with the
variables that apps get in each. Each app lists the environments it
supports, with the arguments its command takes in each:

```yaml
version: 1
environments:
  development:
    env: {APP_ENV: development}
  test:
    env: {APP_ENV: test}
  production:
    env: {APP_ENV: production}

services:
  dev:
    image: node:22-bookworm
    processes:
      api:
        command: pnpm exec nx run api:serve --excludeTaskDependencies
        environments:
          development: --configuration=development
          production: --configuration=production
      web:
        command: pnpm exec nx run web:serve --host=0.0.0.0 --port=4203
        environments:
          development: --mode=dev
          test: --mode=test
          production: --mode=prod
      worker: node worker.js
```

Write `environments: [development, test]` when environments don't set
variables. An environment's `env` reaches every script service and app (in
`install` and `before` too), after the service's `env`.

When the project starts in an environment, each app's arguments for it are
added to its command. An app that lists environments, but not the chosen
one, runs its own default, and `eh up` says so before starting
(`eh select` shows it too). An app without `environments`, such as
`worker`, runs with the same arguments in every environment. Script services take
`environments` the same way, and all of them get the chosen one in
`$OFFLOAD_ENVIRONMENT`.

For Nx workspaces, detection reads the environments from the project, as
Nx and Vite define them:

- a serve target's configurations in `project.json` become
  `--configuration=<name>` (Nx also loads the app's `.env.<name>`);
- for Vite apps without configurations, Vite's mode files (`.env.test`,
  `.env.prod`, and so on, but not `.env.local` or `.env.example`) become
  `--mode=<mode>`, under common names (`.env.prod` is `production`).

To add an environment to an app, define it in the project (a configuration
of its serve target, or a Vite mode file), and run `eh detect` to see
the updated file.

### Connecting apps

When developers run only some apps, the others are often used from a
shared instance, such as the test environment's API. `uses` points an app
at the ones that run on the server instead, by setting variables only when
they run:

```yaml
version: 1
services:
  dev:
    image: node:22-bookworm
    processes:
      web:
        command: pnpm exec vite --host 0.0.0.0 --port 3000
        ports: ["3000"]
        uses:
          api: {VITE_API_URL: "http://localhost:4000"}
      api:
        command: pnpm exec nest start --watch
        env: {PORT: "4000"}
        ports: ["4000"]
        uses:
          search: {SEARCH_URL: "http://search:9200"}
  search:
    image: opensearchproject/opensearch:2
```

When `api` runs, `web` gets `VITE_API_URL`; when it doesn't, `web` keeps
the URL its own configuration names. Names are services or processes.
Apps in the same sandbox reach each other at `localhost`, and other
services by their name. `uses` follows `eh start` and `eh stop`
too: the apps that use what started or stopped restart with the new
variables, and the rest keep running.

### Private package registries

When the project's `.npmrc` names a registry (such as
`@acme:registry=https://npm.pkg.github.com`), its login usually lives in
your own `~/.npmrc`, which isn't part of the project. Elsehost passes just
the login lines for the registries that the project names (not the rest of
your configuration) to the server: into a file that only you can read,
outside the project folder, so it isn't synced, committed, or shown to
Claude Code. Installs read it while they run, and it's removed when the
project stops. `eh up --dry-run` says which registries it passes.

When an install fails, `eh status` says so and shows how it ended,
and the service keeps retrying, so it starts once the cause is fixed.

### Ports

Elsehost opens each service's `ports` on this computer. After the services
start, it also checks which ports they actually listen on, so a wrong or
missing port doesn't leave you with an empty page:

- A script or build service that listens on a port it doesn't list (because
  the port was a guess, or the app picks its own) gets that port opened too:
  at the same number on this computer when it's free, or the next free one.
  Elsehost remembers it for the next start and prints the `ports` line to add
  to `elsehost.yaml` to keep it.
- A service that listens only on `localhost` inside its container can't be
  reached; Elsehost says so and how to fix it (for example `HOST: 0.0.0.0`).
- A service that doesn't listen on a listed port is reported.

`elsehost.yaml` itself isn't changed. Images such as databases open only the
ports they list.

#### Ports that are taken

A port opens at the same number on this computer and on the server, so it
can be taken in either place: by another program, or by another project
(Elsehost names the project when its containers hold the port on the
server). Before starting, `eh up` checks, and for each taken port
suggests the next free one:

```
Some of the project's ports are taken:
  ✗ localhost:3000 (dev › web) is in use by the project "blog" on devbox. Port 3001 is free.
Open it at the free port, on this computer only? [Y/n]
```

In scripts, where nothing can be asked, pass `--move-taken-ports` to accept
the suggestions. Or choose yourself:

```sh
eh ports                    # the project's ports, and where they open
eh ports check devbox       # which are taken, with free ones to use
eh ports move 3000          # open 3000 at the next free port
eh ports move 3000 3100     # or at a port you choose (1024 or above)
eh ports reset              # back to elsehost.yaml's ports
```

Moved ports are kept in `.elsehost/local-ports.json`, on this computer only:
the file isn't committed or synced, and `elsehost.yaml` isn't changed, since
a port that's taken here is usually free on your teammates' computers. Your
app still listens on its own port in its container; only the port you open
it at changes, so links in the app's own configuration that use the old
port (such as a frontend calling `localhost:3000`) need it too.

### Hooks

Hooks run shell commands at points in the project's lifecycle. A plain
command runs on the server, in the project folder; `{local: <command>}` runs
on this computer, in the project folder.

| Hook | Runs | If it fails |
| --- | --- | --- |
| `before_start` | Local hooks before the first sync (so generated files are synced); server hooks after the sync, before the services start | The project doesn't start, and anything already started is stopped |
| `after_start` | After the services start | Same as above |
| `before_stop` | While the services are still running | It's reported, and stopping continues |
| `after_stop` | After the services stop and sync ends | It's reported |

### Compose files

To run a Compose file instead of services, point the manifest at it. Hooks
and sync settings still apply:

```yaml
version: 1
compose: compose.yaml
hooks:
  after_start: [docker compose exec -T web ./manage.py migrate]
```

`eh init` creates this for projects that already have a Compose file.
Publish the ports you want forwarded (for example `"127.0.0.1:3000:3000"`).

`eh eject` turns a manifest's services into a `compose.yaml` (and
`docker/dev-entrypoint.sh` for script services) and points the manifest at
it, keeping hooks and comments. Services with `processes`, environments
with `env`, and `uses` can't be ejected yet: move them into each service
first.

## Configuring with Claude Code

If you have [Claude Code](https://claude.com/claude-code) installed, it can
propose an `elsehost.yaml` for the project. It runs with your own Anthropic
API key: create one in the
[Anthropic Console](https://console.anthropic.com/settings/keys) and keep it
in a file only you can read.

```sh
eh configure --api-key-file ~/anthropic-key   # explains what it does, then asks to continue
eh configure show     # the proposal, the commands it runs, and questions
eh configure apply    # write it to elsehost.yaml (keeping elsehost.yaml.bak)
eh configure discard  # or throw it away
```

Claude Code starts from what detection found, reads the files that answer
its guesses (package and workspace files, Dockerfiles, framework configs,
entry points), and checks its file with the same validation as
`eh up --dry-run` until it's valid. It then proposes the file with a
short summary and any questions that the files can't answer. Answer them
with `eh configure --answer "..."` (repeatable) to get a new proposal.

Claude Code runs confined to this one job:

- It can only read the project, and only with read and search tools: it
  can't run commands or code, use the network, or write or edit files.
  Only Elsehost's own tools are available to it (MCP servers and settings
  from elsewhere are ignored), and anything else is denied without asking.
- It can't read `.env` files, keys and certificates, credential files,
  `.git`, dependencies, or build output. Elsehost gives it the names of the
  variables in env files, never their values.
- Nothing runs: not on the server, not in containers, not on this
  computer. Applying the proposal only writes `elsehost.yaml`, and you start
  the project yourself with `eh up`. Elsehost refuses to apply a
  proposal when `elsehost.yaml` changed after it was made, and checks it
  again before writing.
- It uses your Anthropic API key, never your Claude subscription, as
  Anthropic asks of products that use Claude; usage is billed to your
  Anthropic account. The key is read from a file (`--api-key-file`) or
  standard input (`--api-key-stdin`, with `--yes`), never from arguments, and
  is given only to Claude Code for the run: Elsehost doesn't store or log
  it, and removes a subscription token (`CLAUDE_CODE_OAUTH_TOKEN`) from
  Claude Code's environment. Runs are limited in time (`--timeout`, 15
  minutes by default) and in validations, can be capped in cost
  (`--budget`), and stop on Ctrl-C without leaving anything behind.

`eh configure --json` prints the run's activity as JSON lines, one
event per step:
`{"v":1,"kind":"read","title":"Read apps/web/package.json"}`. Kinds are
`started`, `context`, `read`, `search`, `validate`, `note`, `proposal`,
`finished`, and `error`, and `failed` is true for a step that didn't
succeed. New fields and kinds may be added; ignore ones you don't know.
`eh configure check --json` tells whether Claude Code is installed
and recent enough.

## Running on this computer

The server `local` is this computer: `eh up local` runs the project
with the Docker on this machine (macOS or Linux), the same way it runs on a
server, without SSH. The project is synced to `~/offload/<name>` and runs
from there, so builds and bind mounts behave as they do on a server, and its
ports are published on `127.0.0.1` directly instead of being forwarded.

```sh
eh doctor local   # check Docker and Compose here
eh up local
```

Everything else works the same: `eh down`, `start`, `stop`, `status`,
`remove`, and `share`. Use it to try a project before moving it to a server,
or to share a demo from your laptop. `local` is reserved: an SSH alias named
`local` can't be used as a server.

## Sharing on the internet

`eh share` gives a running app's ports public HTTPS addresses through
[Cloudflare Tunnel](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/),
for demos, teammates, testing on a phone, APIs, and webhooks. The ports keep
working on `localhost` too.

```sh
eh share 3000            # one port, by the port on this computer
eh share web             # by app
eh share api:8000        # by service and container port
eh share --all           # every port the project forwards
eh share list            # shares and their addresses
eh share metrics         # requests, errors, and response codes, per connector
eh share stop 3000       # stop one (or --all)
```

Shares run `cloudflared` connectors in containers on the server, next to the
apps, on the project's networks. They connect out to Cloudflare, so the
server needs no open ports, public address, or firewall change, and it works
behind NAT. Connectors are hardened: a pinned image, read-only file system,
no capabilities, `no-new-privileges`, limited memory, CPU, and processes,
running as an unprivileged user. Their metrics are published only on the
server's loopback. They restart with Docker, and stopping the project
(`eh down`, `eh remove`) removes them.

Each shared app is reached through a small proxy (nginx, hardened like the
connectors) that makes requests look as they do on `localhost`, which is what
dev servers expect:

- The Host header is the one the app sees on this computer (such as
  `localhost:3000`), so dev servers that check it (Vite, webpack, Angular)
  answer.
- The Origin and Referer of the app's own pages name `localhost` too, so dev
  servers that refuse other origins (Next.js's dev resources and server
  actions, webpack's live reload) keep working, WebSockets included. Other
  sites keep their own Origin, so the app's CORS rules still apply to them.
- Redirects and cookies for `localhost` are rewritten to the public address.
- Requests and replies pass through unchanged otherwise: any size, any header,
  streamed.

`--keep-host` skips the proxy and passes the public hostname and
`X-Forwarded-Proto: https`, for apps that build links or redirects from them,
like production behind a load balancer. Proxies are removed with the last
share of their port.

Browsers refuse some ports (such as 6000, reserved for X11): an app forwarded
to one of them answers tools like `curl`, but a browser won't open it. Share
it, or give it another local port.

### Quick links

The default. They need no account: Cloudflare gives each port a random
`trycloudflare.com` address, from its own connector, which changes when the
share restarts. They're meant for testing: Cloudflare limits them to 200
requests in flight, and they don't support Server-Sent Events.

### Custom domains

For stable addresses on your domain, the project gets one Cloudflare tunnel,
run by one connector (`offload-tunnel-<project>`), with a public hostname for
each shared port, as Cloudflare recommends: a tunnel per environment, carrying
many hostnames.

**With a Cloudflare account** (recommended), Elsehost sets everything up.
Create an API token in the Cloudflare dashboard (My Profile, API Tokens,
Create Token, Custom token), with these permissions for your account and the
domains to share on:

| Permission | Why |
| --- | --- |
| Account · Cloudflare Tunnel · Edit | Create the project's tunnel and set its hostnames |
| Zone · DNS · Edit | Point each hostname at the tunnel |
| Zone · Zone · Read | Find the domain and its account |

```sh
eh share domains --api-token-file ~/cf-token          # the domains it can use
eh share --all --domain example.com --api-token-file ~/cf-token
eh share web --domain example.com --hostname demo --api-token-file ~/cf-token
eh share stop web --api-token-file ~/cf-token
```

Each port gets `<app>-<project>.<domain>` (such as `web-shop.example.com`), or
the name given with `--hostname`. Hostnames are one name under the domain,
which Cloudflare's free certificates cover. For each share, Elsehost:

1. finds or creates the project's tunnel, named after the project and a hash
   of the server's user and hostname, so each server gets its own;
2. creates a proxied CNAME record for the hostname, pointing at the tunnel. It
   never changes or removes DNS records it didn't create: if the name is
   taken, that port isn't shared, and it says so;
3. adds a route for the hostname to the app's service and port, before the
   catch-all rule that answers other requests with 404. Rules it doesn't
   manage are kept;
4. starts the project's connector, or reuses it, and reports the address once
   it's served and resolves.

If a step fails, the steps before it are undone. Stopping a share removes its
route and DNS record; stopping the last one also removes the connector and the
tunnel. Stopping the project removes the connector only: the hostnames stay in
your account, showing an error page, until you share again (which reuses
them) or stop with `eh share stop --all --api-token-file …`.

The API token is used only by `eh` on this computer, in requests to
`api.cloudflare.com`; it never reaches the server. Only the tunnel's own token
does (see below). Delete the API token in the Cloudflare dashboard when you no
longer need it.

**With a tunnel token**, you set the hostnames yourself: create a tunnel in
the Cloudflare dashboard (Networks → Tunnels, Cloudflared), add public
hostnames whose services are the apps' services and container ports (such as
`http://web:5173`), and share with the tunnel's token:

```sh
eh share --all --token-file ~/tunnel-token
pbpaste | eh share web --token-stdin
```

The shares are the tunnel's hostnames that reach the project's services;
`eh share` names the service to set for a port without one. Since the
hostnames live in the dashboard, they're removed there; `eh share stop
--all` stops the project's connector.

A tunnel runs in one place at a time. Its token is sent to the server over
SSH's standard input, stored in a file only you can read, mounted read-only
into the connector, and deleted when the connector stops. No token, API or
tunnel, appears in command lines, environment variables, logs, or `--json`
output; they're read from files or standard input only. A token lets whoever
holds it change your account or run the tunnel, so treat it like a password;
the Elsehost app keeps it encrypted by your operating system.

Anyone with a link can open the app. Share only what's safe to show, and stop
sharing when you're done. To limit who can open a shared app on your domain,
add a [Cloudflare Access](https://developers.cloudflare.com/cloudflare-one/applications/configure-apps/self-hosted-public-app/)
application for its hostname, which asks visitors to sign in (for example with
an email code) before Cloudflare lets requests through.

## Changing how a server is reached

A server you reach in more than one way (say, over your local network at
home and through a tunnel when you're away) can be one SSH alias whose
settings you change. After changing them, move what runs there over:

```sh
eh reconnect devbox
```

Forwarded ports stay open while they reconnect: each one connects over the new
route before letting go of the old one, so connections that are already open
(such as a dev server's live reload) finish on the old route, and new ones use
the new one. File syncs pick up where they were. The Elsehost app does this
for you when a host has several connections.

Forwarded ports also stay open when the connection drops (for example, when
the network changes): connections made in the meantime wait for it to come
back, for up to 30 seconds.

## Turning a server on and off

A server at home doesn't have to stay on for projects that aren't running.
Tell Elsehost once how to turn it on and off, with a command for each:

```sh
eh power set devbox --on "wakeonlan 00:11:22:33:44:55" \
  --off 'ssh "$ELSEHOST_SERVER" sudo systemctl suspend'
```

They can be anything that works in your terminal, such as a script that calls
a smart plug. Elsehost runs the same two commands from every place that turns
the server on or off:

| When | How |
| --- | --- |
| By hand | `eh power on devbox`, `eh power off devbox`, or the button on the host's page in the Elsehost app |
| When a project starts there | `eh power set devbox --auto-on`: `eh up` turns the server on first, and waits for it |
| When its last project stops | `eh power set devbox --auto-off`: `eh down` and `eh remove` turn it off if nothing else runs there |
| At a set time | `eh power set devbox --schedule "mon-fri 08:00"` (or `daily 07:30`, `sat,sun 10:00`) |
| When an agent or script is done | `eh power off --if-idle` in the project's folder |

Nothing is automatic until you choose it. To keep a server on that turns off
by itself, run `eh power set devbox --auto-off=false`, or `eh down --keep-on`
to keep it on just once. `eh power status devbox` shows whether it's on, what
runs there, and what last happened; `eh power unset devbox` forgets it all.

**In use.** A server isn't turned off while an Elsehost project runs or starts
there, whichever computer started it, or while this computer syncs a folder
with it. Other containers on the server don't count, so leave `--auto-off` off
if it also runs something you always need. `--force` turns it off anyway.
Forwards and syncs reconnect once it's on again.

**Turning on** finishes when the server answers over SSH and Docker is ready,
for up to 3 minutes (`--wait` changes it).

**Schedules** are run by Elsehost's background daemon, so this computer has to
be on. If it slept through the time, the server turns on when it wakes up,
within an hour. `eh daemon register` starts the daemon when you log in.
Scheduled commands may not have your terminal's `PATH`: use full paths, such
as `/usr/local/bin/wakeonlan`.

**Security.** The settings are yours, on this computer, in a file only you can
read; a project's files can't set or change them. The commands run on this
computer, as you. Don't write passwords or tokens in them: put those in a
script that only you can read, and run that. To let the turn-off command work
without a password, allow only that one command on the server, for example in
`/etc/sudoers.d/elsehost`:

```
me ALL=(root) NOPASSWD: /usr/bin/systemctl suspend
```

Waking over the network has to be enabled in the server's firmware and network
card. Try both commands by hand before choosing anything automatic.

## Removing a project

`eh down` stops the project and deletes what no later start uses: its
containers and networks, their volumes that have no name (Docker creates one
for each folder that an image declares, such as `/data/configdb` in `mongo`),
images that newer builds replaced, and the sync's caches. It keeps what makes
the next start fast: the project's folder on the server (synced files,
dependencies, and caches), its named volumes, and its current images. Keep
data in a named volume (`volumes: ["db-data:/data/db"]`): a volume without a
name never outlives its container.

Projects that end another way are cleaned up too:

- If a start fails, or you press Ctrl-C during it, what started is stopped.
- If the server can't be reached, `eh down` closes the project's connections
  and Elsehost stops its containers once the server answers, as long as
  that's within 30 days. `eh up` cancels it.
- If you delete the folder of a running project, or its `.elsehost`, Elsehost
  notices within about 12 minutes and stops the project on the server. `eh up`
  and `eh down` do it at once.
- If its containers were deleted by hand, the next `eh up` or `eh down`
  deletes the volumes that they left.

`eh remove` deletes the rest:

```sh
eh remove --dry-run   # list what would be deleted
eh remove             # stop it if it runs, list, ask, and delete
```

It deletes the project's containers, networks, volumes (with their data),
the images built for it, its folder on the server, and its registry logins.
Docker Compose labels everything it creates with the project's name, so
Elsehost finds it by that label, even if the Compose file changed. Images
that were pulled (such as `postgres:17`) are shared with other projects and
stay, as do the tools Elsehost installs once per server. Your folder and
`elsehost.yaml` aren't touched, so `eh up` runs the project again from
scratch. Removing a project in the Elsehost app does the same.

## Connecting agents over MCP

Agents in your editor or terminal can work with `elsehost.yaml` through
Elsehost's MCP server, which serves the project in the folder it starts in:

```sh
claude mcp add elsehost -- eh mcp project    # Claude Code
```

Other MCP clients run the same command (`eh mcp project`, with
`--project <folder>` to serve another folder) over stdio. Its tools only
read:

| Tool | Returns |
| --- | --- |
| `get_context` | This guide, the `elsehost.yaml` JSON Schema, what detection finds, the current `elsehost.yaml`, the names (never the values) of variables in env files, and taken local ports |
| `validate_manifest` | The checks of `eh up --dry-run` for a candidate `elsehost.yaml` (or the project's own): problems with field paths and lines, warnings, and the commands it would run |
| `get_selection` | What's chosen to run on this computer, the environment, and the environments each app supports |
| `get_status` | Whether the project runs, and each service's and app's state |

Nothing the tools do starts, stops, or changes anything: agents tell you
which command to run (`eh up`, `eh select`, `eh start`), and
you run it.

## What detection recognizes

`eh init` (and `eh up`, when there's no manifest) drafts the
manifest from what it finds. Every decision is printed, and guesses are
marked `TODO(elsehost)` in the file.

| Kind | Recognized by | Drafts |
| --- | --- | --- |
| Compose | `compose.yaml`, `docker-compose.yml`, ... | `compose: <file>` |
| Nx | `nx.json`, `project.json` | Each application's `serve` (or `dev`) target, from the workspace root |
| Turborepo | `turbo.json` | Each app's dev task through `turbo run --filter`, when `turbo.json` defines it, with `--env-mode=loose` so that the service's `env` reaches it |
| npm, pnpm, Yarn, Bun, Lerna workspaces | `workspaces`, `pnpm-workspace.yaml`, `lerna.json` | Each package with a `dev` or `start` script, with one install for the workspace |
| Node.js | `package.json` | The `dev` (or `start`) script, with the lockfile's package manager and the `.nvmrc`, `.node-version`, `.tool-versions`, or `engines` version |
| Python | `requirements.txt`, `pyproject.toml`, `Pipfile` | Django, FastAPI, Flask, or `main.py`, with pip, uv, Poetry, or Pipenv |
| Go | `go.mod` | `go run` of `main.go` or a `cmd/*` command (Air if `.air.toml` exists) |
| Ruby | `Gemfile` | Rails or Rack |
| Rust | `Cargo.toml` | `cargo run` |
| Anything else | `Dockerfile` | A build service |

Build output (`dist`, `build`, and TypeScript's `*.tsbuildinfo`) isn't
synced: it's rebuilt on the server. In workspaces, libraries that apps import
from their build output (such as `"main": "dist/index.js"`) are built before
the apps start (in the sandbox's `before`, or the shared `install` task with
`--separate-services`), with their `build` script or `tsc -b`. Turborepo and Nx build them as part of an app's task.

Apps without a Dockerfile that share a toolchain run in one
[sandbox](#sandboxes).

PostgreSQL, MySQL, Redis, and MongoDB are added next to the apps that use
them, based on their dependencies (including Prisma schemas) or a connection
URL such as `DATABASE_URL` in `.env`. A URL that points at `localhost` keeps
its credentials, and apps get it with the host changed to the service; a URL
that points at another host (a hosted database) is left alone. Ports that
are taken on this computer or the server are moved to free local ports in
the draft. Ports that can't be read from files (such as ones chosen in code)
are marked as guesses; once the project runs, Elsehost opens the ports that
the services really listen on (see [Ports](#ports)).

Detection only reads files: it never runs project code, never follows
symbolic links out of the project, and reads a bounded number of bytes.

## What's generated, and how it's secured

`eh up` writes the files that run the manifest to `.elsehost/` on every
start; don't edit them. `.elsehost/.gitignore` keeps them out of version
control.

| File | Purpose |
| --- | --- |
| `.elsehost/compose.yaml` | The services, as a Compose file |
| `.elsehost/entrypoint.sh` | Runs script services: drops privileges, installs, runs `before`, then the script |
| `.elsehost/hooks/*.sh` | Server hooks |
| `.elsehost/processes/*.yaml` | The process-compose configuration of each service with `processes` |
| `.elsehost/tools.sh` | Installs process-compose on the server, when a service has `processes` |
| `.elsehost/environments.sh` | Sets the chosen environment's variables, when environments have `env` |
| `.elsehost/session.yml` | Sync, forwarding, and hook order for this computer and server |
| `.elsehost/ports.json` | Ports that services were found listening on, beyond the ones `elsehost.yaml` lists |
| `.elsehost/selection.json` | Which apps run on this computer, and the environment (see [Choosing what runs](#choosing-what-runs)) |
| `.elsehost/proposal.yml`, `.elsehost/proposal.json` | A proposal from `eh configure`, until you apply or discard it |

- Ports are published only on the server's loopback interface and reach
  this computer through SSH, so other machines can't connect to them.
- Script services run as the owner of the project folder, not root, with
  every capability dropped except what's needed to read the project and
  switch users, and with privilege escalation disabled.
- Every service has privilege escalation disabled. Databases are reachable
  only by the project's services unless you give them `ports`.

## Older project files

An `elsehost.yaml` without `version` is a session-format project file (sync
and forward sessions with `beforeCreate`-style hooks). It keeps running
exactly as before. `eh init --force` replaces it with a manifest and
keeps a `.bak` copy.
