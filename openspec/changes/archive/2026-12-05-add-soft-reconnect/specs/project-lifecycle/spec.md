## ADDED Requirements

### Requirement: Forwarded ports survive reconnects
A forwarded port SHALL keep its local listener open while the connection to its remote side is re-established, and connections accepted in the meantime SHALL wait for it, for up to 30 seconds, instead of being refused.

#### Scenario: The network changes
- **WHEN** the SSH connection behind a forwarded port drops and comes back
- **THEN** the local port stays open, and connections made while it was down are forwarded once it's back

### Requirement: Reconnecting to a server
`offload reconnect <server>` SHALL reconnect every running forward and sync that reaches the server over SSH, so that they use its current SSH configuration. A forward SHALL connect over the new route before releasing the old one, and connections already open SHALL finish on the old route.

#### Scenario: Moving from a tunnel to the local network
- **WHEN** a server's SSH alias is pointed at its local address and `offload reconnect` runs while requests hit a forwarded port
- **THEN** no request fails, a connection opened before the switch still works after it, and new connections use the local address
