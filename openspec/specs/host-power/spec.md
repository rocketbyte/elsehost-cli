# host-power Specification

## Purpose

Defines how servers are turned on and off, with commands the developer sets
once per server: by hand, with their projects, at a set time, and from the
Elsehost app.

## Requirements

### Requirement: One set of commands per server
`eh power set <server>` SHALL store, on this computer, the command that turns the server on and the one that turns it off, and `eh power unset <server>` SHALL forget them. `eh power on`, `eh power off`, projects, the schedule, and the desktop app SHALL run these same commands. They SHALL never be read from a project's files. `local` SHALL be refused.

#### Scenario: Set from the terminal, used from the app
- **WHEN** a developer runs `eh power set devbox --on "wakeonlan …" --off "ssh devbox sudo systemctl suspend"`
- **THEN** the app's host for `devbox` shows both commands, and its button runs them

#### Scenario: Changing one setting
- **WHEN** a developer runs `eh power set devbox --auto-off`
- **THEN** the other settings stay as they are

#### Scenario: Nothing to run
- **WHEN** a developer chooses `--auto-off` for a server without a turn-off command
- **THEN** it's refused, saying which command is missing

### Requirement: Safe commands
The commands SHALL run on this computer in the system shell, with the server's name in the `ELSEHOST_SERVER` environment variable and never inserted into the command. The settings file SHALL be readable only by its user. `--settings-stdin` SHALL read settings from standard input.

#### Scenario: A script for several servers
- **WHEN** the turn-off command is `ssh "$ELSEHOST_SERVER" sudo systemctl suspend`
- **THEN** it suspends the server it's set for

### Requirement: Turning on
Turning on SHALL do nothing when the server already answers. Otherwise it SHALL run the turn-on command and wait, up to the server's limit, until the server answers over SSH and Docker is ready. A server that answers but refuses the login SHALL be reported, without running the command.

#### Scenario: Asleep
- **WHEN** `devbox` doesn't answer and a developer runs `eh power on devbox`
- **THEN** the turn-on command runs, and the command finishes once `devbox` answers

#### Scenario: Never answers
- **WHEN** the server doesn't answer within the limit
- **THEN** it fails, saying how long it waited

### Requirement: Turning off
Turning off SHALL be refused while a project runs or starts on the server, naming what runs, unless `--force` is passed. With `--if-idle` a server in use SHALL be left on without failing. If use can't be determined, the server SHALL stay on. It SHALL finish once the server stops answering.

#### Scenario: Another computer's project
- **WHEN** a teammate's project runs on `devbox` and a developer runs `eh power off devbox`
- **THEN** it's refused and names the project

#### Scenario: An agent finishes
- **WHEN** an agent runs `eh power off --if-idle` in a project's folder after its work
- **THEN** the project's server turns off if nothing runs there

### Requirement: Projects turn their server on and off
With `--auto-on`, `eh up` SHALL turn the server on before checking it or starting. With `--auto-off`, `eh down` and `eh remove` SHALL turn it off after the last project stopped. Both SHALL be off by default. `eh down --keep-on` SHALL leave it on. A server that can't be turned off SHALL be a warning, not a failure to stop.

#### Scenario: Last project
- **WHEN** two projects run on `devbox` and both are stopped
- **THEN** it stays on after the first and turns off after the second

#### Scenario: Starting while turning off
- **WHEN** a project starts while its server is being turned off
- **THEN** it waits, and turns the server on again

#### Scenario: Always on
- **WHEN** `--auto-off` isn't chosen
- **THEN** stopping the last project leaves the server on

### Requirement: Turning on at a set time
With `--schedule "<days> <time>"`, the background daemon SHALL turn the server on at that local time on those days, while this computer is on. A time missed by up to an hour because this computer slept SHALL still count. The outcome SHALL be shown by `eh power status` and the app.

#### Scenario: Weekday mornings
- **WHEN** the schedule is `mon-fri 08:00`
- **THEN** the server turns on at 08:00 from Monday to Friday

### Requirement: Power in the desktop app
A host's page SHALL edit these settings and SHALL offer "Turn on" when the host is offline and "Turn off" when it's connected, if the matching command is set. Turning off a host in use SHALL name what runs there and ask again. All of it SHALL go through `eh power`.

#### Scenario: Turn off from the app
- **WHEN** a developer clicks "Turn off" on a host where `shop` runs
- **THEN** the app says that `shop` runs there, and turns it off only if they confirm
