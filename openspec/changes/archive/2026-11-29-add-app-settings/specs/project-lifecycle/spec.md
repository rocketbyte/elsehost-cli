## ADDED Requirements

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
