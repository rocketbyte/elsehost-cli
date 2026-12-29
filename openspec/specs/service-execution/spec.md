# service-execution Specification

## Purpose

Defines how each service in a manifest runs on the server, including how a
plain script is wrapped in a container and exposed on localhost.

## Requirements

### Requirement: Script services run in a wrapper container
A script service SHALL run its `script` with `sh -c` in a container from its toolchain image, with the project folder mounted at `/workspace` and its working directory set to `/workspace/<working_dir>`.

#### Scenario: Script in a subfolder
- **WHEN** a service declares `working_dir: apps/web`, `image: node:22-bookworm`, and `script: pnpm dev`
- **THEN** `pnpm dev` runs in `/workspace/apps/web` inside a `node:22-bookworm` container

#### Scenario: Live edits
- **WHEN** a developer edits a file locally while a script service runs
- **THEN** the change appears inside the container without a rebuild

### Requirement: Script services run as the project owner
Script services SHALL run as the user that owns the project folder on the server, not as root, with privilege escalation disabled, unless the service sets `user: root`.

#### Scenario: Files created by the script
- **WHEN** a script service writes a file into the project
- **THEN** the file is owned by the server user that owns the project folder

### Requirement: Install steps run when dependency files change
A script service's `install` command SHALL run before its script on the first start, and again only when a file listed in `install_watch` or the install command changes.

#### Scenario: Unchanged dependencies
- **WHEN** a project restarts and no watched file changed
- **THEN** the install step is skipped and the output says so

#### Scenario: Changed lockfile
- **WHEN** `pnpm-lock.yaml` is in `install_watch` and changed since the last install
- **THEN** the install step runs again before the script

### Requirement: Setup commands run on every start
A script service's `before` commands SHALL run, in order, inside the service's container before its script or command on every start, and a failing command SHALL stop the service with its output.

#### Scenario: Generate a client
- **WHEN** a service declares `before: [pnpm prisma generate]`
- **THEN** `pnpm prisma generate` runs before the script each time the service starts

### Requirement: One-off tasks
A service with `once: true` SHALL run to completion, and services that depend on it SHALL start only after it exits successfully.

#### Scenario: Shared install
- **WHEN** `install` has `once: true` and `web` depends on `install`
- **THEN** `web` starts after `install` exits with status 0, and doesn't start if it fails

### Requirement: Dependency ordering waits for readiness
A service SHALL start after the services it depends on have started, after those with a health check report healthy, and after one-off tasks complete.

#### Scenario: Database with a health check
- **WHEN** `api` depends on `db`, which declares a health check
- **THEN** `api` starts only after `db` is healthy

### Requirement: Ports open only through the tunnel
Service ports SHALL be published on the server's loopback interface only and forwarded to the same-numbered or declared local port on this computer. The only way a port SHALL become reachable beyond this computer is an explicit `offload share` of that port, which reaches it over an outbound Cloudflare Tunnel and opens no inbound port on the server.

#### Scenario: Port exposure
- **WHEN** a service declares `ports: ["8080:3000"]`
- **THEN** the server doesn't accept connections to it from other machines, and `localhost:8080` on this computer reaches the service

#### Scenario: Shared port
- **WHEN** port 8080 is shared
- **THEN** it's reachable at its public URL, and the server still accepts no connections to it from other machines

### Requirement: Container and build services
Image and build services SHALL run as their image defines, with the manifest's command, environment, volumes, and ports applied; they SHALL NOT have the project mounted unless the manifest declares the mount.

#### Scenario: Database image
- **WHEN** a service declares `image: postgres:17` with a named volume at `/var/lib/postgresql/data`
- **THEN** it runs the image's default command and keeps its data across restarts

#### Scenario: Dockerfile build
- **WHEN** a service declares `build: { context: ., dockerfile: Dockerfile.dev }`
- **THEN** the image is built from `Dockerfile.dev` on the server and run

### Requirement: Environment
A service's environment SHALL combine its `env_file` entries, in order and read with Docker Compose's env file rules, then its `env` map, whose values SHALL be passed literally, without variable interpolation.

#### Scenario: Override
- **WHEN** `.env` sets `PORT=4000` and `env` sets `PORT: "3000"`
- **THEN** the service sees `PORT=3000`

#### Scenario: Dollar sign
- **WHEN** `env` sets `PASSWORD: "a$b"`
- **THEN** the service sees `a$b`

### Requirement: Generated runtime files are reproducible
The runtime SHALL derive everything it runs from the manifest, so the same manifest always produces the same containers; it SHALL NOT keep state that changes behavior outside the manifest and the project files.

#### Scenario: Fresh computer
- **WHEN** a teammate clones the project with its `offload.yml` and runs `offload up`
- **THEN** the same services run with the same commands and ports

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

### Requirement: Processes run side by side
A script service with processes SHALL run its install and `before` steps once, then hand every process to process-compose, which runs them side by side in the same container, prefixing each output line with the process name. Commands SHALL run with `sh -c` exactly as written. Stopping the service SHALL stop every process and everything it started.

#### Scenario: Output is labeled
- **WHEN** process `api` prints a line
- **THEN** the service's log shows `[api] <line>`

#### Scenario: Stopping the service
- **WHEN** the service is stopped
- **THEN** every process and everything it started stops

#### Scenario: Commands are passed through
- **WHEN** a process command contains `$PORT` or braces
- **THEN** the shell receives them unchanged

### Requirement: Processes restart on their own
A process that exits SHALL restart after 2 seconds without stopping the others, and its whole process group SHALL be stopped (SIGTERM, then SIGKILL after 10 seconds) so that its ports are free for the restart.

#### Scenario: A process crashes
- **WHEN** one of two processes is killed
- **THEN** it restarts and listens on its port again, and the other keeps serving

### Requirement: Supervisor installation
When a service has processes, the runtime SHALL install a pinned process-compose release on the server before the services start, downloading it once per version, rejecting an archive whose SHA-256 checksum doesn't match, and linking it into the project's `.offload/bin`, which SHALL NOT be synced.

#### Scenario: Wrong checksum
- **WHEN** the downloaded archive doesn't match its pinned checksum
- **THEN** the installation fails naming both checksums, and nothing is installed

#### Scenario: Missing supervisor
- **WHEN** a service with processes starts without process-compose installed
- **THEN** it fails and says to run `offload up` again

### Requirement: Settings apply in layers
An app SHALL get its service's `env`, then the chosen environment's `env` (in `install` and `before` too), then its own `env`, then the variables of the apps it uses that run, each overriding the last. A process with `working_dir` SHALL run there.

#### Scenario: Environment and app variables
- **WHEN** the service sets `LEVEL=service`, the chosen environment `LEVEL=environment`, and the process `LEVEL=process`
- **THEN** the process sees `LEVEL=process`, and the environment's other variables

### Requirement: App readiness
A process with a `healthcheck` SHALL be reported as starting until its check passes, without being restarted by it.

#### Scenario: A slow app
- **WHEN** a process runs, but its health check doesn't pass yet
- **THEN** `offload status` shows it as starting

### Requirement: Running services use few resources
Each container's log SHALL be limited in size. When the server's Docker supports it, a service whose health check sets no `interval` SHALL be checked often only until it's ready; otherwise it SHALL be checked as often for as long as it runs.

#### Scenario: Idle database
- **WHEN** a database with `healthcheck: pg_isready` is ready, on Docker Engine 25 or later
- **THEN** it's checked every 30 seconds

#### Scenario: Older Docker
- **WHEN** the server runs Docker Engine 24, or its version isn't known because checks were skipped
- **THEN** the generated Compose file has no start interval, and the project starts

### Requirement: Package stores drop what isn't used
After an install succeeds, packages in the project's pnpm store that nothing links SHALL be deleted. Starts that skip the install SHALL NOT be slowed down.

#### Scenario: Unchanged dependencies
- **WHEN** a project restarts and its dependencies didn't change
- **THEN** the store isn't pruned
