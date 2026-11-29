## MODIFIED Requirements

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

## ADDED Requirements

### Requirement: Supervisor installation
When a service has processes, the runtime SHALL install a pinned process-compose release on the server before the services start, downloading it once per version, rejecting an archive whose SHA-256 checksum doesn't match, and linking it into the project's `.offload/bin`, which SHALL NOT be synced.

#### Scenario: Wrong checksum
- **WHEN** the downloaded archive doesn't match its pinned checksum
- **THEN** the installation fails naming both checksums, and nothing is installed

#### Scenario: Missing supervisor
- **WHEN** a service with processes starts without process-compose installed
- **THEN** it fails and says to run `offload up` again
