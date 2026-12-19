## MODIFIED Requirements

### Requirement: Stop order
`offload down` SHALL run `before_stop` hooks, stop the project's shares and delete their tokens from the server, stop the services, end sync and forwarding, and then run `after_stop` hooks.

#### Scenario: Backup before stop
- **WHEN** `before_stop` runs `./scripts/backup.sh`
- **THEN** it runs while the services are still running

#### Scenario: Shared project stops
- **WHEN** a project with two shares is stopped
- **THEN** both public URLs stop working, no share container remains, and no tunnel token remains on the server

## ADDED Requirements

### Requirement: Removing a project removes its shares
`offload remove` SHALL list and delete the project's share containers and tunnel tokens from the server, along with the rest of what it removes.

#### Scenario: Leftover share
- **WHEN** a project is removed while a share container of it exists
- **THEN** the share container is listed and deleted, and no tunnel token of the project remains on the server
