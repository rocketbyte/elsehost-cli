## Why

Ports in a drafted `offload.yml` are sometimes guesses (an app that picks its
port in code), and apps sometimes listen somewhere else than the manifest
says. Then `localhost` shows an empty page ("didn't send any data") with no
explanation, and developers have to dig through container logs.

## What Changes

- After a manifest project starts, `offload up` checks which TCP ports each
  script and build service listens on in its container.
- Undeclared ports that a service listens on are published, forwarded to
  this computer (at the same port when free, otherwise the next free one),
  and remembered in `.offload/ports.json` for the next start.
- Services that listen only on their container's loopback interface, and
  declared ports that nothing listens on, are reported with fixes.
- `offload.yml` is never changed, and declared ports never move.

## Impact

- New `proprietary/pkg/listen` package, and port discovery in
  `proprietary/cmd/offloadcli`.
- A small, generic `AddForward` and `Flush` API next to `Start` and
  `Terminate` in `cmd/offload/project`, so forwards added to a running
  project end with it.
