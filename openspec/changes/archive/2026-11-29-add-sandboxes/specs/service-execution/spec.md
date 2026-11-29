## ADDED Requirements

### Requirement: Processes run side by side
A script service with processes SHALL run its install and `before` steps once, then every process side by side in the same container, prefixing each output line with the process name. Stopping the service SHALL stop every process.

#### Scenario: Output is labeled
- **WHEN** process `api` prints a line
- **THEN** the service's log shows `api | <line>`

#### Scenario: Stopping the service
- **WHEN** the service is stopped
- **THEN** every process and everything it started stops

### Requirement: Processes restart on their own
A process that exits SHALL restart without stopping the others, after a delay that doubles from 1 to 30 seconds while it keeps exiting quickly. Each process SHALL run in its own session where `setsid` is available, and everything it started SHALL stop before it restarts.

#### Scenario: A process crashes
- **WHEN** one of two processes is killed
- **THEN** it restarts and listens on its port again, and the other keeps serving
