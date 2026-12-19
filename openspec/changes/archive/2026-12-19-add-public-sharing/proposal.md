# Share running apps on the internet, and run projects on this computer

## Why

Offload makes a project's ports reachable on the developer's own computer
(`http://localhost:<port>`), and nowhere else. That's the right default, but
it stops short of what developers need next: showing a demo to a client,
letting a teammate or a phone try a branch, or pointing a webhook (Stripe,
GitHub, Slack) at an API. Today they reach for a separate tunneling tool,
configure it by hand on the server, and lose track of which link points
where.

Separately, Offload only runs projects on another machine over SSH. Developers
who want the same managed, reproducible stack on the machine they're sitting
at (to try Offload before they have a server, or when they're offline) have
no way to do it.

## What Changes

- `offload share` publishes a running app's port on the internet through a
  Cloudflare Tunnel, next to its local forward, which keeps working:
  - **Quick link**: a temporary `https://<random>.trycloudflare.com` address,
    with no Cloudflare account.
  - **Your domain**: a stable hostname from the developer's own Cloudflare
    tunnel, using its token, for long-running demos and APIs.
- Each shared port runs in its own small, hardened `cloudflared` container on
  the host, next to the project. Sharing never restarts the project, and each
  share stops on its own.
- `offload share list`, `offload share stop`, and `offload share metrics`
  show, stop, and measure shares (requests, errors, responses by status, open
  requests, edge connections and locations), with `--json` for the app.
- Stopping or removing a project stops and removes its shares and their
  tokens.
- `offload up local` runs a project on this computer the same way it runs on
  a server: synced into `~/offload/<project>`, run with Docker, and opened at
  the same `localhost` ports, with no SSH. Sharing works there too.
- Elsehost (0.5.0) adds:
  - a **Share** action on each forwarded port, showing the public link with
    Copy, Open, and Stop
  - a **Sharing** tab with live metrics
  - a place to keep Cloudflare tunnel tokens, encrypted by the operating
    system
  - **This computer** as a host

## Capabilities

### New Capabilities
- `public-sharing`: sharing a running app's port on the internet through
  Cloudflare Tunnel, managing shares, and reporting their metrics, in the CLI
  and the desktop app.
- `local-host`: running projects on this computer through the same lifecycle
  as a server.

### Modified Capabilities
- `project-lifecycle`: stopping and removing a project also ends its shares.
- `service-execution`: ports stay on loopback, and an explicit share is the
  one way a port leaves the host.
- `desktop-project-configuration`: the app shows and manages shares and offers
  this computer as a host.

## Out of Scope

- Creating Cloudflare tunnels, DNS records, or Access policies through the
  Cloudflare API. Developers create a tunnel and its public hostname in the
  Cloudflare dashboard and give Offload the token. The docs explain how to
  put Cloudflare Access in front of a hostname.
- Tunnel providers other than Cloudflare. The share package keeps the
  provider behind one type so another can be added later.
- UDP, raw TCP, or SSH services. Shares are HTTP(S) only.
- Running projects on this computer on Windows: Windows hosts are still
  servers reached over SSH.
- Shares that outlive their project. A share is part of a running project.

## Impact

- Runtime:
  - new `proprietary/pkg/share` package
  - `offload share` commands
  - local host support in `proprietary/pkg/remote` and
    `proprietary/pkg/autoconfig`
  - share cleanup in the generated session file and in `offload remove`
- Desktop:
  - shared types
  - IPC
  - live polling
  - projects view
  - settings (Cloudflare tokens)
  - hosts (this computer)
  - state migration to version 3
- The JSON contract only gains fields and commands. Elsehost 0.5.0 needs
  runtime 0.24.0 to share; with an older runtime, it hides sharing.
