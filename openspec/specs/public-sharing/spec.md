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
A share SHALL use one of two modes. A **Quick link** (the default) needs no account and gets a random `trycloudflare.com` hostname. A **custom domain** uses the project's Cloudflare tunnel, connected either with a Cloudflare API token (`--domain`) or with a tunnel token (`--token-file`, `--token-stdin`). Tokens SHALL NOT be accepted as command-line arguments, and malformed tokens SHALL be rejected before anything starts.

#### Scenario: Your domain
- **WHEN** the developer shares `api:8000` with a tunnel token whose dashboard route sends `api.example.com` to `http://api:8000`
- **THEN** the share's URL is `https://api.example.com`

#### Scenario: Tunnel without a matching route
- **WHEN** the tunnel token's public hostnames don't route to the shared app
- **THEN** the share fails, a connector started for it is removed, and the message names the Service value to enter in the Cloudflare dashboard

#### Scenario: Malformed token
- **WHEN** the token file doesn't hold a Cloudflare tunnel token
- **THEN** the command fails without contacting the host

### Requirement: Shares are isolated and hardened
Each Quick link SHALL run in its own `cloudflared` container, and a project's custom-domain shares SHALL run in one connector container per project on its host. Every connector SHALL use an image pinned by digest; run as a non-root user with a read-only root filesystem, no capabilities, and `no-new-privileges`; have memory, CPU, and process limits; have automatic updates off; reach apps over the project's container network; and publish metrics only on the host's loopback interface.

#### Scenario: Nothing new listens publicly
- **WHEN** a port is shared
- **THEN** the host accepts no new connections from other machines, and the connector's metrics port is bound to 127.0.0.1 only

#### Scenario: One share stops alone
- **WHEN** a project has two shares and one is stopped
- **THEN** the other share and the project's services keep running

#### Scenario: Three APIs on one tunnel
- **WHEN** three ports of a project are shared on a custom domain
- **THEN** one connector runs for the project, serving three hostnames

### Requirement: Secrets stay secret
Tunnel tokens and Cloudflare API tokens SHALL NOT appear in a command line, a container's environment or `docker inspect` output, logs, error messages, or JSON output. A tunnel token SHALL reach the host over SSH's standard input, be readable only by the developer's user, reach the connector as a read-only mounted file, and be deleted from the host when its connector stops. An API token SHALL only be sent to Cloudflare's API, and SHALL never reach the host.

#### Scenario: Inspecting the connector
- **WHEN** someone runs `docker inspect` on a custom-domain connector, or `ps` on the host or this computer
- **THEN** no token is in the output

#### Scenario: API token stays local
- **WHEN** a port is shared through a connected Cloudflare account
- **THEN** the API token is used only in requests to `api.cloudflare.com`, and the host only receives the tunnel token

### Requirement: Starting fails cleanly
`offload share` SHALL wait until the connector has an edge connection and a public URL, for up to 45 seconds. If that doesn't happen, it SHALL remove the connector and report why, using the connector's last log lines.

#### Scenario: No route to Cloudflare
- **WHEN** the host can't reach Cloudflare's edge
- **THEN** the command fails within 45 seconds with the connector's reason, and no share container remains

### Requirement: Listing and stopping shares
`offload share list` SHALL list the project's shares: Quick links from their connectors, and custom-domain shares from the routes of the project's tunnel that reach its services. Each reports its name, connector, hostname, service and ports, mode, whether Offload manages its route, URLs, state, and start time. `offload share stop <name|port>` SHALL stop one share, and `--all` all of them.

#### Scenario: Connector restarted
- **WHEN** the host reboots while a Quick link is shared
- **THEN** the connector restarts by itself, and `share list` reports its new URL

#### Scenario: App stopped
- **WHEN** the shared app is stopped with `offload stop web`
- **THEN** its share is listed as `app-stopped` and resumes serving when the app starts again

#### Scenario: Route managed in the dashboard
- **WHEN** the developer stops one port shared with a tunnel token
- **THEN** the error says to remove its public hostname in the Cloudflare dashboard, or to stop all of the project's custom-domain shares

### Requirement: Share metrics
`offload share metrics` SHALL report, per connector, its total requests, request errors, responses by status code, in-flight requests, edge connections, edge locations, and uptime, without requiring any tool on the host beyond Docker and SSH. Each share in `share list` names its connector, so metrics can be shown next to its shares.

#### Scenario: Metrics after traffic
- **WHEN** a shared URL has served 10 requests, 2 of them with status 404
- **THEN** `share metrics` reports 10 requests for its connector, with 2 under 404

#### Scenario: Metrics unavailable
- **WHEN** the server doesn't allow SSH port forwarding
- **THEN** the share is still listed with its URL, and metrics are reported as unavailable with the reason

### Requirement: Machine-readable sharing
`offload share`, `share list`, `share stop`, and `share metrics` SHALL accept `--json`. That output follows the same additive contract as the other commands, and failures produce `{"error": …}`.

#### Scenario: JSON share
- **WHEN** the desktop app runs `offload share 5173 --json`
- **THEN** the output is one JSON object with the share's name, mode, URLs, and state

### Requirement: Sharing in the desktop app
Elsehost SHALL offer, for a running project, to share each forwarded port, to share all of them at once, and to stop sharing all of them. Before sharing, it SHALL say that anyone with the link can open the app, and that Quick links are temporary. A shared port SHALL show its public URL, Copy, Open, and Stop actions, and its state. A Public access tab SHALL show the project's ports, their URLs, and each connector's traffic, refreshed while the tab is visible.

#### Scenario: Share from the app
- **WHEN** the developer clicks Share on `localhost:3000` and confirms Quick link
- **THEN** within seconds the port shows a public URL with Copy, Open, and Stop

#### Scenario: Share all from the app
- **WHEN** the developer clicks Share all on a project that forwards three ports
- **THEN** each of the three ports shows a public URL, and ports that couldn't be shared say why

#### Scenario: Older runtime
- **WHEN** the runtime has no `share` command
- **THEN** the app hides sharing and everything else works as before

### Requirement: Tunnel tokens in the desktop app
Elsehost SHALL store Cloudflare API tokens and tunnel tokens under names the developer chooses, encrypted with the operating system's credential storage and kept in the main process; it SHALL NOT save them where that storage only obfuscates. The renderer SHALL only receive a token's name, kind, and non-secret details (the domains an API token can use, a tunnel's id), and tokens SHALL reach the runtime over standard input.

#### Scenario: Saved token
- **WHEN** the developer saves a token and shares with it
- **THEN** the app's renderer, logs, and the runtime's command line never contain the token

### Requirement: Custom domains through a Cloudflare account
With `--domain <zone>` and an API token, `offload share` SHALL create or reuse the project's remotely-managed tunnel, add an ingress rule for the port (ending the rules with a catch-all), create a proxied CNAME to the tunnel, keep the project's connector running, and report the URL once it's served. Hostnames default to `<app>-<project>.<zone>` and SHALL be one label under the zone. Stopping a share SHALL remove its rule and DNS record, and stopping the last one SHALL delete the tunnel.

#### Scenario: Share on a connected domain
- **WHEN** the developer runs `offload share api --domain example.com --api-token-stdin` in project `shop`
- **THEN** `https://api-shop.example.com` serves the app, with no dashboard steps

#### Scenario: Stop one of several
- **WHEN** two ports are shared on `example.com` and one is stopped with the API token
- **THEN** its hostname and DNS record are removed, and the other keeps serving without interruption

#### Scenario: Missing permission
- **WHEN** the API token lacks DNS Edit for the zone
- **THEN** the share fails before the host is changed, naming the missing permission

### Requirement: Existing DNS records are never changed
Offload SHALL only update or delete DNS records it created (their comment starts with `offload:`). When another record already uses a requested hostname, the share SHALL fail without changing anything, and say to choose another hostname.

#### Scenario: Hostname already in use
- **WHEN** `www.example.com` already has an A record, and the developer shares with `--hostname www.example.com`
- **THEN** the share fails, and the A record is unchanged

### Requirement: Share all
`offload share --all` SHALL share every port the running project forwards, in the chosen mode. A custom domain SHALL update the tunnel once and run one connector. Ports that fail SHALL be reported next to those that succeeded, and the command SHALL fail only when none could be shared.

#### Scenario: Share all as Quick links
- **WHEN** a running project forwards ports 3000 and 8000, and the developer runs `offload share --all`
- **THEN** both ports get Quick links

### Requirement: Listing usable domains
`offload share domains` SHALL list the active zones an API token can use, with their account, and check that the token can manage tunnels in those accounts; with `--json` for the desktop app.

#### Scenario: Token check
- **WHEN** the developer saves an API token in the app
- **THEN** the app shows the domains it can share on, or the missing permission

### Requirement: Shared apps see requests as on localhost
Unless the public hostname is kept, a shared app SHALL be reached through a proxy that sends the Host header `localhost:<local port>`, rewrites an Origin or Referer of the share's own public address to `http://localhost:<local port>`, leaves other sites' Origin unchanged, and removes forwarding headers. It SHALL rewrite redirects and cookies for `localhost` to the public hostname, and pass WebSockets, streamed and large bodies, and any header.

#### Scenario: A Next.js dev server
- **WHEN** a Next.js dev server is shared with a Quick link and opened in a browser
- **THEN** the page hydrates, its server actions answer, and its live-reload WebSocket connects

#### Scenario: Other sites
- **WHEN** another site's page sends a request to the share
- **THEN** the app receives that site's Origin

#### Scenario: Redirect to localhost
- **WHEN** the app redirects to `http://localhost:<local port>/path`
- **THEN** the visitor is sent to `https://<public hostname>/path`

### Requirement: Share proxies are hardened and temporary
A share proxy SHALL use an image pinned by digest, run as a non-root user with a read-only root filesystem, no capabilities, `no-new-privileges`, and memory, CPU, and process limits, and publish no port. It SHALL be removed when no share uses its app port.

#### Scenario: Last share of a port stops
- **WHEN** the only share of an app port stops
- **THEN** its proxy is removed, and proxies of other shared ports keep running
