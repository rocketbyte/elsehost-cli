## MODIFIED Requirements

### Requirement: Port conflicts
Before starting, the runtime SHALL check each local port on both loopback addresses (`127.0.0.1` and `[::1]`, when available) and, when one is in use, fail naming the service, the port, and how to change it in the manifest; the runtime SHALL NOT silently move a declared port.

#### Scenario: Port in use
- **WHEN** local port 3000 is in use and a service declares `ports: ["3000"]`
- **THEN** `offload up` fails naming the service and suggests `ports: ["3001:3000"]`

#### Scenario: Port in use on IPv6 only
- **WHEN** another program listens on `[::1]:5173` and a service declares `ports: ["5173"]`
- **THEN** `offload up` reports the port as in use
