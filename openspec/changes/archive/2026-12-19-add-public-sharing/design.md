# Design: public sharing and the local host

## Context

A running project is a Compose project in `~/offload/<name>` on a host.
Its ports are published on the host's loopback interface only, and Mutagen
forwards each one to `localhost` on the developer's computer. Everything the
runtime does on a host goes through one function, `remote.Run`, which pipes a
POSIX script to `ssh <server> sh -s`. The generated session file
(`.offload/offload.yml`) runs `ssh <server> "…"` commands around the sync
and forwarding sessions.

Cloudflare's connector, `cloudflared`, makes outbound-only connections to
Cloudflare's edge, so the host needs no open inbound port, router change,
or public IP. We verified these facts against cloudflared 2026.12.2:

- `tunnel --url <origin>` with no account creates a Quick Tunnel on a random
  `trycloudflare.com` hostname. Its metrics server answers `/quicktunnel`
  with `{"hostname":"…"}`.
- `tunnel run --token-file <path>` (`TUNNEL_TOKEN_FILE`) runs a
  remotely-managed tunnel without putting the token in argv or the
  environment.
- `--metrics <addr>` serves Prometheus metrics at `/metrics`, along with
  `/ready`, `/healthcheck`, `/debug/pprof` and `/debug/vars`. The pprof and
  vars endpoints are why the metrics server must never be reachable from
  outside the host.
- The useful series:
  - `cloudflared_tunnel_total_requests`
  - `cloudflared_tunnel_request_errors`
  - `cloudflared_tunnel_concurrent_requests_per_tunnel`
  - `cloudflared_tunnel_response_by_code{status_code}`
  - `cloudflared_tunnel_ha_connections`
  - `cloudflared_tunnel_server_locations{connection_id,edge_location}`
  - `process_start_time_seconds`
- The `cloudflare/cloudflared` image is distroless (no shell or curl) and
  runs as uid 65532. It sets `NO_AUTOUPDATE=true`, and its index covers
  linux/amd64 and linux/arm64.

## Goals / Non-Goals

**Goals:**
- One action shares a port and returns a URL in seconds. Stopping it is
  just as fast and doesn't touch the project.
- Shares survive host reboots, cloudflared crashes, and the developer's
  computer sleeping, for as long as the project runs.
- Secrets never leak, and the connector is as constrained as a container
  can be.
- The CLI owns all logic, and the desktop app only renders `--json`.
- This computer becomes a host by changing the transport in one place, not
  by building a second code path.

**Non-Goals:**
- Managing Cloudflare resources through the API.
- Other tunnel providers.
- Shares that outlive their project.

## Decisions

### 1. One connector container per share, outside the Compose project

Each share is `docker run -d` of the pinned cloudflared image, named
`offload-share-<project>-<service>-<port>`.

- *Alternative: a service in the generated Compose file.* Rejected. Adding
  or removing a share would rewrite the file and run `compose up`, which can
  recreate services. `--remove-orphans` would also delete shares on every
  start, and user-supplied Compose files (`compose:`) aren't ours to edit.
- *Alternative: one connector for all of a project's shares, with ingress
  rules.* Rejected. Quick Tunnels serve a single origin, and stopping one
  share would restart the others.

Containers are labeled as follows. They must not carry
`com.docker.compose.project`, which would make Compose treat them as
orphans.

- `dev.offload.share=1`
- `dev.offload.project=<project>`
- `dev.offload.service=<service>`
- `dev.offload.port=<containerPort>`
- `dev.offload.local-port=<localPort>`
- `dev.offload.mode=quick|domain`
- `dev.offload.tunnel=<tunnelId>`, in Your domain mode

The running containers are the single source of truth. `share list` reads
them with `docker ps --filter label=dev.offload.share=1 --filter
label=dev.offload.project=<p>`, so no state file can go stale.

### 2. The connector reaches the app over the project's network

The connector is started on the network of the service's running container,
which it finds with `docker compose ps -q --status running <service>` and
`docker inspect`. The origin is `http://<service>:<containerPort>`.

- *Alternative: `--network host` and `127.0.0.1:<hostPort>`.* Rejected.
  Docker Desktop (this computer, on macOS) doesn't route host networking to
  the host's loopback, and it would give the connector the host's whole
  network.
- *Alternative: `--network container:<app>`.* Rejected. The connector would
  die whenever the app container is recreated, such as by `offload start`.

With Compose DNS, the service name keeps resolving across recreations, and
`--restart unless-stopped` reconnects the connector after a reboot.

### 3. Hardening of the connector

The image is pinned by digest, as
`cloudflare/cloudflared:2026.12.2@sha256:1984c699…`, in one constant
updated on release. The connector runs with:

- `--read-only` and `--tmpfs /tmp:size=8m`
- `--cap-drop ALL` and `--security-opt no-new-privileges:true`
- `--memory 128m`, `--cpus 0.5` and `--pids-limit 128`
- `--restart unless-stopped`
- log rotation through `--log-opt max-size=1m --log-opt max-file=2`
- `--user <uid>:<gid>`. This is the host user's ids, so the connector can
  read a mode-0600 token file and is never root. When the host user is
  root, the token file is handed to 65532, which the connector then runs
  as.

cloudflared also gets the following arguments:

- `tunnel --no-autoupdate --loglevel info`
- `--protocol auto`, which uses QUIC and falls back to HTTP/2 where UDP is
  blocked
- `--edge-ip-version auto`
- `--metrics 0.0.0.0:20241`, published only on
  `-p 127.0.0.1::20241`

The host's Docker assigns a free loopback port for metrics, so no port is
reserved, and the metrics server is unreachable from other machines and from
the internet.

In Your domain mode, the tunnel is remotely managed. Its public hostnames
and their origins are set in the Cloudflare dashboard, and cloudflared
ignores `--url`. Once connected, Offload reads the tunnel's configuration
from the metrics server's `/config`, which returns
`{"version":…,"config":{"ingress":[{"hostname","service"},…]}}`. The
share's URLs are the hostnames whose `service` is the share's origin,
`http://<service>:<containerPort>`.

If no rule points at the origin, the share fails and the connector is
removed. The message gives the exact value to enter in the dashboard: the
tunnel's public hostname with Service `http://<service>:<containerPort>`.
A tunnel token is used by one share at a time, so a tunnel's hostnames never
point at two shares.

### 4. Tokens

The developer gives the CLI a token with `--token-file <path>` or on
standard input with `--token-stdin`. It's never accepted as an argument,
since arguments show in `ps` and shell history. The CLI validates its shape,
which is base64 JSON with `a`, `t` and `s` fields: a malformed token fails
before anything starts, and the account and tunnel ids give clear messages.

The token travels inside the `remote.Run` script over SSH's standard input,
the same way registry logins do. It's written with `umask 077` to
`~/.offload-credentials/<project>/shares/<share>.token` and mounted
read-only at `/run/offload/token`. It's deleted when the share stops, when
the project stops (the session file's stop hook) and on `offload remove`.
It never appears in argv, a container's environment, `docker inspect`, logs
or JSON.

The desktop app keeps tokens encrypted with Electron `safeStorage` (the
system keychain or credential store), in the main process only. It pipes a
token to `offload share --token-stdin` and never sends it to the renderer.

### 5. Getting the URL and metrics without tools on the host

The metrics port is on the host's loopback, and the host may lack curl.
`remote.Dial(ctx, server, "127.0.0.1:<port>")` runs
`ssh -o BatchMode=yes -W 127.0.0.1:<port> <server>`. That gives a byte
stream to the port over the existing SSH configuration. On the local host,
it's a plain `net.Dial`. One HTTP/1.0 request per stream reads
`/quicktunnel` (Quick link) and `/metrics`. Neither needs a tool on the
host, and both reuse the transport and errors that SSH already explains.

Sharing waits up to 45 seconds for two things: `/ready` answers 200 (at
least one edge connection), and, in Quick link mode, `/quicktunnel` returns
a hostname. If either doesn't happen in time, the last lines of `docker
logs` explain why, and the container is removed so nothing half-started
lingers.

Metrics are parsed from the Prometheus text format by a small parser in the
share package. It handles only the counter and gauge lines Offload reads, so
it needs no new dependency.

### 6. Lifecycle

- The generated session file's stop hook removes the project's share
  containers and `~/.offload-credentials/<project>/shares`, before
  `compose down`. `offload down` and the app's Stop both go through it.
- `offload remove` also lists and deletes containers labeled
  `dev.offload.project=<name>`.
- `share` refuses when the project isn't running, or when the service
  isn't. A share whose app stops keeps its connector, and Cloudflare
  answers 502 until the app is back. `share list` reports this as "app
  stopped".
- **Durability.** `unless-stopped` brings connectors back after a reboot or
  Docker restart. A Quick link gets a new hostname when its connector
  restarts, and `share list` always reports the current one. A Your domain
  share keeps its hostname, so it's the mode to recommend for anything
  long-lived.

### 7. The local host

`local` is a reserved server name, and `remote.IsLocal(server)` is the only
test. Everything else stays on one code path:

- `remote.Run` runs `sh -s` locally (`/bin/sh`) instead of `ssh <server> sh
  -s`. `remote.Dial` uses `net.Dial`.
- The generated session file uses `sh -c "…"` where it used `ssh <server>
  "…"`, and the quoting is identical. The sync beta is a local path,
  `~/offload/<name>`. Mutagen syncs local to local, which keeps the
  project's own folder clean.
- No forwarding sessions are created, because Compose already publishes
  `127.0.0.1:<localPort>` on this computer. The plan still lists its ports,
  so the JSON keeps describing them.
- `summarizeProjectFile` reads the server back as `local` when the sync's
  remote side is a local path.
- `doctor` names the checks "This computer" and accepts macOS and Linux as
  platforms. It skips the server-port probe, which on this computer is the
  same as the local probe. `reconnect` ignores the local host.
- On Windows, `offload up local` explains that this computer can't be a host
  there yet.

The name `local` was already a valid SSH alias. A developer who has `Host
local` in `~/.ssh/config` can write `ssh://local` or `user@local` to mean
the server.

### 8. Desktop

- **Hosts.** `kind: 'ssh' | 'local'`. This computer is a host with no
  connections editor, added with one click once `offload doctor --json
  local` passes. State version 3 adds `kind: 'ssh'` to existing hosts.
- **Shares.** These are new IPC channels:
  - `shares:list`, `shares:start`, `shares:stop` and `shares:metrics`
  - `tokens:list`, `tokens:save` and `tokens:remove`

  Their arguments are validated in `ipc.ts`, as today. `live.ts` polls
  `share list --json` every 10 seconds per running project while the window
  is visible, and every 3 seconds while a share starts or the Sharing tab is
  open. Metrics are polled only while the Sharing tab is visible.
- **UX.**
  - Each forwarded port gets a share icon button. It opens a small panel
    with Quick link or Your domain, and the domain option has a saved-token
    picker. One line states the effect: "Anyone with the link can open this
    app." A note says Quick links are temporary and best for demos.
  - A shared port shows a globe chip with the hostname and Copy, Open and
    Stop buttons, plus a state dot (Starting, Live, App stopped, Error).
  - The project header shows "Shared · N" with "Stop sharing all".
  - The Sharing tab lists shares with these metrics:
    - requests, with a sparkline from in-memory samples
    - the error rate and a 2xx/3xx/4xx/5xx breakdown
    - open requests
    - edge connections and locations
    - uptime
  - Settings → Cloudflare holds named tokens (name, then a paste field).
    Saved tokens show only their name and tunnel id.
- **Older runtimes.** The app reads `offload share --help`'s exit status
  once per runtime and hides sharing when the command is missing.

## Risks / Trade-offs

- **Quick Tunnels have no uptime guarantee and limit concurrent requests.**
  The UI labels them temporary and recommends Your domain for anything
  shared beyond a demo.
- **A public link exposes a development server, with its debug pages and
  stack traces, to anyone who has the URL.**
  - Sharing is always an explicit action for one port, the link is unlisted
    and random, and stopping is one click.
  - The docs explain Cloudflare Access for Your domain links.
  - Nothing is shared automatically when a project starts.
- **`ssh -W` needs `AllowTcpForwarding` on the server.** If it's off, metrics
  aren't available, but sharing still works: the URL then comes from
  `docker logs`, read through `remote.Run`. `share list` marks metrics as
  unavailable and says why.
- **Pinning by digest means updates ship with the runtime.** That's
  intended: the image changes only through a reviewed runtime release.

## Migration Plan

1. Release runtime 0.24.0: `offload share` and local hosts. The session-file
   change takes effect at each project's next `offload up`.
2. Release Elsehost 0.5.0 bundling runtime 0.24.0.
3. Rolling back is safe. An older runtime ignores share containers, and
   `offload remove` from 0.24.0 cleans them up.

## Open Questions

None blocking. Managing Cloudflare through its API (creating tunnels and
DNS records from a scoped API token) is the natural next step after this.
