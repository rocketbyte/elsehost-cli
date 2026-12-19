# public-sharing Specification

## Purpose

Defines how `offload share` and the Elsehost app put a running project's ports on
the internet through Cloudflare Tunnel connectors next to the app: quick links
and the developer's own domain, their addresses, metrics, lifecycle, and how
tunnel tokens are kept secret.

## Requirements

### Requirement: Share a running app's port
`offload share <target>` SHALL make one port of the running project reachable on the internet over HTTPS through a Cloudflare Tunnel. The local forward SHALL keep working. The target is either a local port the project forwards (as shown at `http://localhost:<port>`) or `<service>[:<containerPort>]`; the container port may be omitted when the service publishes one port. Sharing SHALL NOT restart, rebuild, or otherwise change the project's services.

#### Scenario: Share by local port
- **WHEN** a running project forwards `localhost:5173` from service `web` port 5173, and the developer runs `offload share 5173`
- **THEN** it prints an `https://…trycloudflare.com` URL that serves the app, and `http://localhost:5173` still works

#### Scenario: Project not running
- **WHEN** the developer runs `offload share 5173` while the project is stopped
- **THEN** nothing starts, and the error says to start the project first

#### Scenario: Unknown target
- **WHEN** the target matches no forwarded port or service
- **THEN** the error lists the ports that can be shared

#### Scenario: Already shared
- **WHEN** the port is already shared
- **THEN** the existing share is reported, and no second connector starts

### Requirement: Two ways to share
A share SHALL use one of two modes:
- **Quick link**, the default, needs no Cloudflare account and gets a random `trycloudflare.com` hostname.
- **Your domain** runs the developer's remotely-managed Cloudflare tunnel from its token, given with `--token-file <path>` or `--token-stdin`. Its URLs are the tunnel's public hostnames that route to the shared app.

The token SHALL NOT be accepted as a command-line argument. A malformed token SHALL be rejected before anything starts.

#### Scenario: Your domain
- **WHEN** the developer shares `api:8000` with a tunnel token whose dashboard route sends `api.example.com` to `http://api:8000`
- **THEN** the share's URL is `https://api.example.com`

#### Scenario: Tunnel without a matching route
- **WHEN** the tunnel's public hostnames don't route to the shared app
- **THEN** the share fails, its connector is removed, and the message names the Service value to enter in the Cloudflare dashboard

#### Scenario: Malformed token
- **WHEN** the token file doesn't hold a Cloudflare tunnel token
- **THEN** the command fails without contacting the host

### Requirement: Shares are isolated and hardened
Each share SHALL run in its own `cloudflared` container on the host. The container SHALL meet all of these:
- It uses an image pinned by digest.
- It runs as a non-root user, with a read-only root filesystem, no capabilities, and `no-new-privileges`.
- It has memory, CPU, and process limits.
- Its automatic updates are off.
- It reaches the app over the project's container network.
- It publishes its metrics server only on the host's loopback interface.

#### Scenario: Nothing new listens publicly
- **WHEN** a port is shared
- **THEN** the host accepts no new connections from other machines, and the connector's metrics port is bound to 127.0.0.1 only

#### Scenario: One share stops alone
- **WHEN** a project has two shares and one is stopped
- **THEN** the other share and the project's services keep running

### Requirement: Secrets stay secret
A tunnel token SHALL reach the host over SSH's standard input. On the host, it's only readable by the developer's user, and the connector reads it from a read-only mounted file. The token SHALL NOT appear in any of these places:
- a command line
- a container's environment or `docker inspect` output
- logs
- error messages
- JSON output

It SHALL be deleted from the host when its share stops or its project stops.

#### Scenario: Inspecting the connector
- **WHEN** someone runs `docker inspect` on a Your domain connector, or `ps` on the host or this computer
- **THEN** the token isn't in the output

### Requirement: Starting fails cleanly
`offload share` SHALL wait until the connector has an edge connection and a public URL, for up to 45 seconds. If that doesn't happen, it SHALL remove the connector and report why, using the connector's last log lines.

#### Scenario: No route to Cloudflare
- **WHEN** the host can't reach Cloudflare's edge
- **THEN** the command fails within 45 seconds with the connector's reason, and no share container remains

### Requirement: Listing and stopping shares
`offload share list` SHALL list the project's shares, read from the host's containers. For each, it reports:
- its name
- service, container port, and local port
- mode
- URLs
- state: `starting`, `live`, `app-stopped`, or `error`
- start time

`offload share stop <name|port>` SHALL stop one share, and `offload share stop --all` all of the project's shares.

#### Scenario: Connector restarted
- **WHEN** the host reboots while a Quick link is shared
- **THEN** the connector restarts by itself, and `share list` reports its new URL

#### Scenario: App stopped
- **WHEN** the shared app is stopped with `offload stop web`
- **THEN** its share is listed as `app-stopped` and resumes serving when the app starts again

### Requirement: Share metrics
`offload share metrics [<name|port>]` SHALL report, per share, these values from the connector's own metrics:
- total requests
- request errors
- responses by status code
- in-flight requests
- edge connections
- edge locations
- uptime

It SHALL read them without requiring any tool on the host beyond Docker and SSH.

#### Scenario: Metrics after traffic
- **WHEN** a shared URL has served 10 requests, 2 of them with status 404
- **THEN** `share metrics` reports 10 requests, with 2 under 404

#### Scenario: Metrics unavailable
- **WHEN** the server doesn't allow SSH port forwarding
- **THEN** the share is still listed with its URL, and metrics are reported as unavailable with the reason

### Requirement: Machine-readable sharing
`offload share`, `share list`, `share stop`, and `share metrics` SHALL accept `--json`. That output follows the same additive contract as the other commands, and failures produce `{"error": …}`.

#### Scenario: JSON share
- **WHEN** the desktop app runs `offload share 5173 --json`
- **THEN** the output is one JSON object with the share's name, mode, URLs, and state

### Requirement: Sharing in the desktop app
Elsehost SHALL offer to share each forwarded port of a running project. Before sharing, it SHALL say that anyone with the link can open the app, and that Quick links are temporary. A shared port SHALL show:
- its public URL
- Copy, Open, and Stop actions
- its state

The project SHALL offer to stop all its shares. A Sharing tab SHALL show each share's metrics, refreshed while the tab is visible.

#### Scenario: Share from the app
- **WHEN** the developer clicks Share on `localhost:3000` and confirms Quick link
- **THEN** within seconds the port shows a public URL with Copy, Open, and Stop

#### Scenario: Older runtime
- **WHEN** the runtime has no `share` command
- **THEN** the app hides sharing and everything else works as before

### Requirement: Tunnel tokens in the desktop app
Elsehost SHALL store Cloudflare tunnel tokens under a name the developer chooses. The tokens are encrypted with the operating system's credential storage and kept in the main process. The renderer SHALL only ever receive a token's name and tunnel id, and tokens SHALL reach the runtime over standard input.

#### Scenario: Saved token
- **WHEN** the developer saves a token named "Demo domain" and shares with it
- **THEN** the app's renderer, logs, and the runtime's command line never contain the token
