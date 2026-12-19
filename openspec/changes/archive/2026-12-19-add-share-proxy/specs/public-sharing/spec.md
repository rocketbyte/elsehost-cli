## ADDED Requirements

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
