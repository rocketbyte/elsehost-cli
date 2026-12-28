## Why

A server at home often runs only to serve projects, yet it stays on all day.
Turning it on before working and off afterwards is manual, and easy to forget
when an agent finishes long after the developer has left. Elsehost already
knows when a project needs its server and when nothing runs there anymore.

## What Changes

- `eh power` turns a server on and off with two commands that the developer
  sets once per server, on this computer. `eh power on`, `eh power off`,
  projects, the schedule, and the desktop app all run the same two commands.
- `eh up` can turn the server on first and wait for it. `eh down` and
  `eh remove` can turn it off once nothing else runs there. Both are off until
  chosen, and `eh down --keep-on` skips it once.
- A server can be turned on at a set time on chosen days, by the background
  daemon.
- The desktop app edits these settings on a host's page and has a button that
  turns the host on or off, through the CLI.

## Out of scope

- Knowing how to wake or suspend particular hardware: the commands say how.
- Turning a server off at a set time. An agent or script runs `eh power off`
  when its work is done.
- Turning off this computer (`local`).
- Keeping secrets for the commands: they belong in a script the command runs.

## Impact

- Specs: host-power (new).
- Runtime: proprietary/pkg/power, `eh power`, `up`, `down`, `remove`, and a
  hook for background work in the daemon.
- Desktop: a host's page, and new requests to the runtime.
- Without power settings, nothing changes and nothing extra is checked.
