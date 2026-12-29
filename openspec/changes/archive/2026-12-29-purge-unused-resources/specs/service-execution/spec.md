## ADDED Requirements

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
