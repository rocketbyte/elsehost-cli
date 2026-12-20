# Shared apps see requests as they do on localhost

## Why

A shared dev server gets the public address in the Origin and Referer of its
own pages, although Host names `localhost`. Dev servers that refuse other
origins break: Next.js blocks its dev resources (the page never hydrates, its
live-reload WebSocket fails) and server actions, and webpack refuses its
live-reload WebSocket. Redirects to `localhost` send visitors nowhere.
Elsehost also names each port by its container (such as `dev`), not by the
process that listens on it, and its Open button opens a project's first port
even when browsers refuse it (such as 6000).

## What changes

- **A proxy per shared app port.** Connectors reach each app through a small
  hardened nginx container that makes requests look as they do on this
  computer: Host, and the Origin and Referer of the app's own pages, name
  `localhost:<port>`; forwarding headers are dropped; other sites keep their
  Origin. Redirects and cookies for `localhost` are rewritten to the public
  address. Quick links and custom-domain routes use the same proxy; it's
  removed with the last share of its port. `--keep-host` bypasses it.
- **Process names.** `offload up --dry-run --json` gives each forward a
  `label`, the process that listens on it.
- **Listening ports on Docker Desktop.** Checking which ports services
  listen on reads the socket tables inside containers when their processes
  aren't in the host's `/proc`.
- **Elsehost** names ports by process, opens the first port browsers can open,
  explains ports they refuse, and reports links it couldn't open.

## Impact

- `proprietary/pkg/share` (proxy, scripts, list, managed), `proprietary/pkg/listen`,
  `proprietary/cmd/offloadcli/json.go`; Elsehost renderer.
