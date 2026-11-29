# Design

## Context

See proposal.md (Why). Today `offload up` re-runs detection on each start
(`pkg/detect`), patches it with `offload.config.yml`, generates
`.offload/compose.yaml`, and writes a "managed" session-format `offload.yml`
that the upstream project runner (`cmd/offload/project`) executes:
`beforeCreate` → forwarding sessions → sync sessions (flushed) →
`afterCreate`, and `beforeTerminate` → terminate sessions → `afterTerminate`.
The runner `chdir`s to the session file's folder and resolves relative paths
from there, and it keeps a lock file next to it while the project runs.

Constraints: keep MIT-derived code untouched (all work is under
`proprietary/`), keep session-format `offload.yml` files working, no new
dependencies, and keep the desktop's JSON contract additive.

## Goals / Non-Goals

**Goals:**
- One developer-owned, committed file that fully describes how a project runs.
- Detection as a one-time scaffolder whose guesses are visible in the file.
- Any script runnable as a container service without writing a Dockerfile.
- Hooks with predictable order and failure behavior.
- Clear package boundaries: schema, detection, generation, orchestration.

**Non-Goals:**
- Editing the manifest from the desktop UI (it opens the file instead).
- Multiple servers per project, or remote-root customization (unchanged).
- Watching files for changes while running (sync already does that).
- Kubernetes or non-Docker runtimes.

## Decisions

### 1. `offload.yml` is the manifest; the session file is generated

A file is a manifest when it has a top-level `version` key; otherwise it's a
session-format file and runs as before. The manifest compiles into
`.offload/session.yml` (session format), which the existing runner executes
via `project.Start(".offload/session.yml")`. Sync's alpha is `..` because the
runner resolves paths from `.offload/`.

*Alternatives:* a new file name (`offload.project.yml`) avoids format
sniffing but adds a second file for the same purpose and breaks the
"offload.yml is the project" mental model; extending the upstream runner to
read the manifest would spread proprietary behavior into MIT code.

### 2. Package boundaries

```
manifest  (schema, strict parse, validation with line numbers, YAML writer
           with comments)                       ← no other proprietary deps
detect    (reads the project, returns Draft{Manifest, Steps, Guesses})
                                                ← depends on manifest
stack     (Manifest → Compose file, entrypoint, hook scripts, ignores)
                                                ← depends on manifest
autoconfig(Compose project + hooks → session file plan; unchanged API for
           Compose analysis, gains hook phases)
offloadcli(commands: init, detect, up, down, eject; wires the above)
```

`detect` never generates Compose; `stack` never inspects project files. This
keeps detection heuristics replaceable and generation deterministic.

### 3. Schema (version 1)

```yaml
version: 1
name: shop                  # optional; Compose project and server folder
compose: compose.yaml       # OR services (exclusive)
hooks:
  before_start: [./scripts/migrate.sh, {local: npm run codegen}]
  after_start: []
  before_stop: []
  after_stop: []
sync:
  ignore: [/uploads]
services:
  web:
    image: node:22-bookworm # toolchain for script, or the service image
    build: {context: ., dockerfile: Dockerfile.dev, target: dev, args: {}}
                            # or build: ./api
    working_dir: apps/web   # script services; relative to the project
    install: pnpm install
    install_watch: [package.json, pnpm-lock.yaml]
    before: [pnpm prisma generate]
    script: pnpm dev --host 0.0.0.0
    command: redis-server --appendonly yes   # image/build services
    ports: ["3000", "8080:3000"]
    env: {NODE_ENV: development}
    env_file: [.env]
    volumes: [db-data:/var/lib/postgresql/data, ./config:/etc/app:ro]
    depends_on: [db]
    healthcheck: pg_isready -U app           # or {test, interval, timeout,
                                             #     retries, start_period}
    once: true              # one-off task
    user: root              # script services; default is the folder owner
    enabled: false
```

Parsing uses `yaml.Node` decoding with `KnownFields(true)` for unknown-field
errors, then a validation pass that walks the node tree in parallel so every
error carries `path` and `line`. Errors are collected (not first-only) so the
desktop can show them all.

*Alternatives:* reusing the Compose schema directly (Compose already exists
via `compose:`), JSON Schema validation (new dependency, weaker messages).

### 4. Script wrapping

A script service becomes a Compose service with: its image or build, the
project bind-mounted at `/workspace`, `working_dir: /workspace/<dir>`,
`init: true`, entrypoint `/bin/sh /workspace/.offload/entrypoint.sh`, and
command `[before..., script]`. The entrypoint (carried over from #8):

1. drops to the project folder owner with `setpriv` (unless `user: root`);
2. puts `$HOME/.local/bin` on `PATH` and enables Corepack shims for pnpm and
   Yarn when Corepack exists and they're missing;
3. runs `install` when the hash of `install_watch` files plus the command
   changed (stamp per service under `$HOME`);
4. runs each setup argument with `sh -c` (failing fast), then `exec`s the
   last argument.

`HOME=/workspace/.offload/home` keeps caches on the server between runs and
is excluded from sync. Hardening: `cap_drop: ALL` plus `DAC_READ_SEARCH,
SETUID, SETGID`, and `no-new-privileges`. `user: root` keeps Docker's default
capabilities and skips the user switch. Image and build services keep their
image's entrypoint and user and get `no-new-privileges`.

`depends_on` conditions are derived: `service_completed_successfully` for
`once` targets, `service_healthy` for targets with a health check, otherwise
`service_started`. Ports are published as `127.0.0.1:<local>:<container>`
and forwarded from `localhost:<local>`.

`env` values are `$`-escaped; `env_file` paths are passed to Compose
relative to `.offload/` (`../.env`). Named volumes are declared at the top
level; bind sources must stay inside the project.

### 5. Hooks compile into session hooks

| Manifest | Session file |
|---|---|
| local `before_start` | `beforeCreate` (before `mkdir` on the server) |
| — | `beforeCreate`: `ssh S "mkdir -p DIR"` |
| server `before_start` | `afterCreate`: `ssh S "cd DIR && sh .offload/hooks/before_start.sh"` |
| — | `afterCreate`: `docker compose -f F up -d --build --remove-orphans` |
| `after_start` | `afterCreate`, in order |
| `before_stop` | `beforeTerminate`, before `compose down`, failures reported but tolerated |
| `after_stop` | `afterTerminate`, failures tolerated |

Server hooks are written to `.offload/hooks/<phase>.sh` (synced) so arbitrary
shell needs no quoting through SSH; each script `cd`s to the project root,
echoes and runs each command with `set -e`. Local hooks are emitted as
`cd .. && <command>` entries (the runner's working folder is `.offload/`),
which works under both `/bin/sh` and `cmd.exe`. If `offload up` fails after
the runner created sessions, it calls `project.Terminate` to roll back.

*Alternative:* orchestrating hooks in `offloadcli` around `project.Start`
would duplicate the runner's ordering and lock handling.

### 6. Server is per computer

`offload up <server>` writes the server into `.offload/session.yml`; a later
`offload up` reads it back from there. `.offload/` is gitignored (generated
`.gitignore` with `*`), so teammates choose their own servers.

### 7. Scaffolding writes comments

`detect` keeps its heuristics but returns `Draft{Manifest, Steps, Guesses}`
where a guess is `{Path: "services.web.ports", Reason: "framework default"}`.
`manifest.Marshal` encodes to a `yaml.Node` tree and attaches
`# TODO(offload): <reason>` line comments by path, plus a header explaining
the file. Port probing at scaffold time picks a free local port
(`"3001:3000"`) and records it as a guess; at start time ports are never
moved.

### 8. Errors and JSON

`manifest.Error{Path, Line, Message}` implements `error`; a `ValidationError`
aggregates them. `up --dry-run --json` adds `manifest: {file, valid, errors,
services, hooks}`; `detect --json` adds `draft` (the manifest), `yaml` (the
rendered file), and `guesses`. Old fields stay.

## Risks / Trade-offs

- [Format sniffing by `version` could misclassify] → session files never had
  a `version` key; parsing errors name the mode that was assumed.
- [Corepack shims fetch pnpm/Yarn at first run] → cached in `.offload/home`;
  developers can pin with `packageManager` or replace with an explicit
  `install`.
- [Server port = local port can collide between projects on one server] →
  doctor reports it with the service and a `ports:` fix; developers map a
  different local port.
- [Removing `offload.config.yml` drops a feature from #8] → unreleased; a
  leftover file produces a warning pointing at `offload.yml`.
- [Local hooks run arbitrary commands] → they come from the developer's own
  committed file, exactly like npm scripts; the desktop never edits them.

## Migration Plan

- Session-format `offload.yml`: unchanged.
- Managed `offload.yml` from #8 (`# offload:managed`): replaced by a
  scaffolded manifest on the next `offload up` or `offload init`, with a note.
- Leftover `offload.config.yml`: warning only.
- Rollback: revert the change; session files keep working throughout.
