## MODIFIED Requirements

### Requirement: Ports open only through the tunnel
Service ports SHALL be published on the server's loopback interface only and forwarded to the same-numbered or declared local port on this computer. The only way a port SHALL become reachable beyond this computer is an explicit `offload share` of that port, which reaches it over an outbound Cloudflare Tunnel and opens no inbound port on the server.

#### Scenario: Port exposure
- **WHEN** a service declares `ports: ["8080:3000"]`
- **THEN** the server doesn't accept connections to it from other machines, and `localhost:8080` on this computer reaches the service

#### Scenario: Shared port
- **WHEN** port 8080 is shared
- **THEN** it's reachable at its public URL, and the server still accepts no connections to it from other machines
