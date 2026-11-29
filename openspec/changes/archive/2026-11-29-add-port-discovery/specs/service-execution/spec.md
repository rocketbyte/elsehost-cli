## ADDED Requirements

### Requirement: Port discovery
After a manifest project's services start, `offload up` SHALL check which TCP ports each enabled script and build service (other than one-off tasks) listens on in its container, and SHALL open undeclared ports on this computer without changing `offload.yml`.

#### Scenario: App listens on another port
- **WHEN** a service lists port 3000 but listens only on 8080
- **THEN** port 8080 is published and forwarded to `localhost:8080` (or the next free port), it is remembered in `.offload/ports.json` so that it opens from the start next time, and the `ports` line to add to `offload.yml` is printed

#### Scenario: Service without ports
- **WHEN** a script service lists no ports but listens on 9100
- **THEN** port 9100 is opened on this computer the same way

#### Scenario: Listening only inside the container
- **WHEN** a service listens on a listed port only on its container's loopback interface
- **THEN** a warning explains that it can't be reached and how to make it listen on all interfaces

#### Scenario: Unused declared port
- **WHEN** a service steadily listens on known ports, but not on a listed one
- **THEN** a warning names the unused port, without waiting for the discovery timeout

#### Scenario: Databases
- **WHEN** an image service, such as a database, listens on a port it doesn't list
- **THEN** the port isn't opened, so databases stay reachable only by the project's services

#### Scenario: Project stops
- **WHEN** the project stops
- **THEN** the forwards for discovered ports are removed with the rest of the project
