## ADDED Requirements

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
