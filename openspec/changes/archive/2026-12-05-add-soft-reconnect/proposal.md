# Reconnect to a server without closing forwarded ports

## Why

A server is often reachable in more than one way: directly on the local
network, and through a tunnel from elsewhere. Moving running projects from
one route to the other meant restarting them, and whenever a forwarded port's
remote side dropped (such as on a network change), its local listener closed
for up to 15 seconds, so the browser saw refused connections.

## What Changes

- Forwarded ports keep listening while their remote side reconnects;
  connections made in the meantime wait for it (up to 30 seconds), and
  reconnecting starts at once, then backs off.
- Resuming a forward that's already forwarding reconnects its remote side
  without closing its listener: the new connection is made first, and
  connections that are open finish on the old one (for up to 5 minutes).
- `offload reconnect <server>` reconnects every forward and sync that reaches
  a server over SSH, so that they use its current SSH configuration.
