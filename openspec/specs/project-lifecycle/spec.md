# project-lifecycle Specification

## Purpose

Defines how `offload up` and `offload down` run a manifest project on a server,
including hook order, server choice, and compatibility with older files.

## Requirements

### Requirement: Start order
`offload up` SHALL validate the manifest, run local `before_start` hooks, sync the project, run server `before_start` hooks, start the services, and then run `after_start` hooks; ports are forwarded once the services start.

#### Scenario: Migration before start
- **WHEN** `before_start` runs `./scripts/migrate.sh` on the server
- **THEN** the script runs after the project is synced and before the services start

#### Scenario: Local code generation before sync
- **WHEN** `before_start` contains `{ local: npm run codegen }`
- **THEN** it runs on this computer before the first sync, so its output reaches the server

#### Scenario: Invalid manifest
- **WHEN** the manifest fails validation
- **THEN** nothing is synced or started and the errors are printed

#### Scenario: Large project
- **WHEN** the first sync of a project takes longer than creating the sync session
- **THEN** server hooks and services start only after the first sync finishes, so `.offload/compose.yaml` and the project files are on the server

#### Scenario: No longer generated files
- **WHEN** a file that an earlier start generated in `.offload` (such as the Compose file after an eject) is no longer generated
- **THEN** it's removed on this computer and on the server, and the sync doesn't bring it back

### Requirement: Stop order
`offload down` SHALL run `before_stop` hooks, stop the project's shares and delete their tokens from the server, stop the services, end sync and forwarding, and then run `after_stop` hooks.

#### Scenario: Backup before stop
- **WHEN** `before_stop` runs `./scripts/backup.sh`
- **THEN** it runs while the services are still running

#### Scenario: Shared project stops
- **WHEN** a project with two shares is stopped
- **THEN** both public URLs stop working, no share container remains, and no tunnel token remains on the server

### Requirement: Hook execution
Server hooks SHALL run with `sh -c` in the synced project folder on the server; local hooks SHALL run in the project folder on this computer. Hook output SHALL stream to the user, and a failing start hook SHALL abort `offload up`.

#### Scenario: Failing hook
- **WHEN** a `before_start` hook exits with status 1
- **THEN** `offload up` stops, prints the hook output, and stops anything it started

#### Scenario: Failing stop hook
- **WHEN** a `before_stop` hook fails
- **THEN** `offload down` reports it and still stops the project

### Requirement: Server chosen per computer
The server SHALL be given as an argument to `offload up`, and the runtime SHALL remember it for the project on this computer, outside the manifest, so later `offload up` and `offload down` can omit it.

#### Scenario: Remembered server
- **WHEN** `offload up homelab` ran before and the developer runs `offload up`
- **THEN** the project starts on `homelab`

#### Scenario: Teammate on another server
- **WHEN** two developers share the manifest and run `offload up` with different servers
- **THEN** the manifest is unchanged and each runs on their own server

### Requirement: Generated files live in .offload
Files the runtime generates to run a manifest SHALL be written under `.offload/` in the project, rebuilt on every start, excluded from sync except where the server needs them, and excluded from version control by a generated `.gitignore`.

#### Scenario: Hand edits to generated files
- **WHEN** a developer edits `.offload/compose.yaml` and runs `offload up`
- **THEN** the file is regenerated from the manifest

### Requirement: Session-format files keep working
An `offload.yml` without a `version` field SHALL be treated as a session-format file and run exactly as before this change.

#### Scenario: Existing project
- **WHEN** a project's `offload.yml` declares `sync` and `forward` sessions without `version`
- **THEN** `offload up` runs those sessions as before

### Requirement: Ejecting to Compose
`offload eject` SHALL write the manifest's services as a standalone `compose.yaml` and update the manifest to `compose: compose.yaml`, keeping its hooks and sync settings.

#### Scenario: Eject
- **WHEN** `offload eject` runs on a manifest with services
- **THEN** `compose.yaml` runs the same services and the manifest points at it

### Requirement: Port conflicts
Before starting, the runtime SHALL check each local port on both loopback addresses (`127.0.0.1` and `[::1]`, when available) and, when one is in use, fail naming the service, the port, and how to change it in the manifest; the runtime SHALL NOT silently move a declared port.

#### Scenario: Port in use
- **WHEN** local port 3000 is in use and a service declares `ports: ["3000"]`
- **THEN** `offload up` fails naming the service and suggests `ports: ["3001:3000"]`

#### Scenario: Port in use on IPv6 only
- **WHEN** another program listens on `[::1]:5173` and a service declares `ports: ["5173"]`
- **THEN** `offload up` reports the port as in use

### Requirement: Machine-readable output
`offload up --dry-run --json` and `offload detect --json` SHALL include the manifest (or detected draft), the validation errors with locations, and the services with their ports, as additive fields.

#### Scenario: Validation errors in JSON
- **WHEN** `offload up --dry-run --json` runs on an invalid manifest
- **THEN** the output lists each error with its field path and line

### Requirement: Removing a project cleans the server
`offload remove` SHALL stop the project if it runs, list what it deletes, ask before deleting (unless `--yes`), and delete from the server every container, network, volume, and image that carries the project's Compose project label, the project's folder, and its registry logins. It SHALL NOT delete pulled images, other projects' resources, or the project folder on the developer's computer, and SHALL refuse to delete a server folder other than Offload's folder for the project.

#### Scenario: Removing a project with a database
- **WHEN** a project with a built image and a database volume is removed
- **THEN** its containers, volume, network, built image, and server folder are gone, and the pulled database image stays

#### Scenario: Listing first
- **WHEN** a developer runs `offload remove --dry-run`
- **THEN** what would be deleted is listed, and nothing changes

### Requirement: The app removes projects from their host
Removing a project in the desktop app SHALL run the same removal on its host before forgetting it, and when the host can't be cleaned, SHALL say why and offer to only forget the project.

#### Scenario: Unreachable host
- **WHEN** a project's host can't be reached during removal
- **THEN** the app shows the reason, and removes the project from Elsehost only if the developer agrees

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

### Requirement: Removing a project removes its shares
`offload remove` SHALL list and delete the project's share containers and tunnel tokens from the server, along with the rest of what it removes.

#### Scenario: Leftover share
- **WHEN** a project is removed while a share container of it exists
- **THEN** the share container is listed and deleted, and no tunnel token of the project remains on the server

### Requirement: Stopping leaves nothing unused
Stopping a project SHALL delete its containers and networks, its containers' volumes that have no name, the images that newer builds of it replaced, and its sync data on this computer and on the server. It SHALL keep named volumes, the project's folder, its package caches, and pulled images, and SHALL NOT delete anything of other projects. A start that fails or is interrupted SHALL clean up the same way.

#### Scenario: Image that declares a volume
- **WHEN** a project runs `mongo:7.0` with a named volume for `/data/db`, and is stopped
- **THEN** the volume without a name that Docker created for `/data/configdb` is deleted, and the named volume stays with its data

#### Scenario: Services can't be stopped
- **WHEN** stopping the services fails
- **THEN** no volume or image is deleted, and the project can be stopped again

#### Scenario: Failed start
- **WHEN** a service never becomes healthy and `eh up` fails
- **THEN** no container, unnamed volume, sync session, or SSH connection of the project remains

#### Scenario: Interrupted start
- **WHEN** the developer presses Ctrl-C while `eh up` starts the services
- **THEN** what started is stopped and cleaned up before `eh up` ends

### Requirement: Projects that end another way are cleaned up
What a project leaves behind when it ends without `eh down` SHALL be deleted without the developer's help, and SHALL NOT make starting a project wait. A project that was started again SHALL NOT be stopped by cleaning up an earlier run of it.

#### Scenario: Containers removed by hand
- **WHEN** the project's containers were deleted with Docker, and the project starts again
- **THEN** the volumes without a name of the earlier containers are deleted in the background

#### Scenario: Server can't be reached
- **WHEN** `eh down` runs while the server is off
- **THEN** the project's connections on this computer end at once, and the daemon stops its services on the server once it answers, for up to 30 days

#### Scenario: Project folder deleted
- **WHEN** a running project's folder is deleted from this computer
- **THEN** within about 12 minutes the daemon ends its connections, and stops its services on the server, keeping its named volumes

#### Scenario: Disk not mounted
- **WHEN** the folder that holds the project's folder doesn't exist
- **THEN** the project keeps running

#### Scenario: State deleted
- **WHEN** `.elsehost` was deleted while the project ran, and the developer runs `eh up` or `eh down`
- **THEN** the earlier run is stopped first
