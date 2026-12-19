## ADDED Requirements

### Requirement: This computer as a host in the app
Elsehost SHALL offer "This computer" as a host. It's added after the runtime's checks for `local` pass, and it has no connection settings. Projects SHALL run on it, stop, and share as they do on other hosts. Saved hosts from earlier versions SHALL keep working unchanged.

#### Scenario: Add this computer
- **WHEN** Docker runs on this computer and the developer chooses Add host → This computer
- **THEN** the host is added, its status shows this computer's Docker, and projects can be started on it

#### Scenario: Upgrade
- **WHEN** Elsehost 0.5.0 opens state saved by 0.4.0
- **THEN** every saved host is an SSH host, and nothing else changes
