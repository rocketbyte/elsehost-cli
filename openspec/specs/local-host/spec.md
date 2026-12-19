# local-host Specification

## Purpose

Defines `local`, the server name for this computer, so projects run with the
local Docker the same way they run on an SSH server, in the runtime and in the
Elsehost app.

## Requirements

### Requirement: This computer as a host
The server name `local` SHALL mean this computer. `offload up local`, `doctor local`, `inspect local`, `ports check local`, `down`, `start`, `stop`, `remove`, and `share` SHALL work as they do for a server: through the same scripts, the same lifecycle, and the same JSON, with no SSH.

#### Scenario: Run on this computer
- **WHEN** a developer with Docker on macOS runs `offload up local` in a project folder
- **THEN** the project is synced into `~/offload/<project>`, its services run in Docker on this computer, and its ports open at the same `localhost` ports as on a server

#### Scenario: Remembered
- **WHEN** a project last ran with `offload up local` and the developer runs `offload up`
- **THEN** it runs on this computer again

### Requirement: No forwarding on this computer
On this computer, ports SHALL be published by Docker on 127.0.0.1 at their local port numbers, and no forwarding sessions SHALL be created.

#### Scenario: Ports
- **WHEN** a service declares `ports: ["8080:3000"]` and runs on `local`
- **THEN** `localhost:8080` reaches it, other machines can't, and `offload forward list` shows no forward for it

### Requirement: Checks for this computer
`offload doctor local` SHALL name the checks "This computer", SHALL accept macOS and Linux, and SHALL check Docker and Docker Compose as it does on a server. On Windows, `local` SHALL be refused with an explanation.

#### Scenario: Docker not running
- **WHEN** Docker Desktop isn't running and the developer runs `offload doctor local`
- **THEN** the Docker check fails and says to start Docker
