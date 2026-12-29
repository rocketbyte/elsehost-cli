## Why

Servers and developers' computers slowly fill up. Stopping a project removes
its containers, but leaves the volumes without a name that Docker created for
them, images that newer builds replaced, and the sync's caches on both sides.
While a project runs, its containers' logs have no limit, and every service
with a health check is checked every 2 seconds for as long as it runs. For a
database, each check is a new client process and connection, which it logs.

## What Changes

- Stopping a project (`eh down`, `eh remove`, and a start that fails) deletes
  what no later start uses: its containers' volumes without a name, its
  replaced images, containers of services it no longer has, and its sync data
  on both sides.
- Projects that end another way are cleaned up too: containers deleted by
  hand, an interrupted start, a server that can't be reached during
  `eh down`, and a project whose folder or `.elsehost` was deleted. The daemon
  checks every 2 minutes, and finishes what couldn't be done.
- Each container keeps at most 30 MB of logs.
- With Docker Engine 25 or later, services are checked every 2 seconds until
  they're ready, and then every 30 seconds. An `interval` in the project file
  applies all the time, as before.
- After an install, pnpm's store drops the packages that nothing links.
- After an update, the new daemon starts only once the old one has exited.

## Out of scope

- Deleting anything that makes the next start fast: named volumes, package
  caches, dependencies, and pulled images. `eh remove` does that.
- Leftovers of other tools, and of projects stopped by earlier versions.
- One SSH connection per sync and forward, which end with the project.

## Impact

- Specs: project-lifecycle, service-execution.
- Runtime: `.elsehost/stop.sh` (generated), the generated Compose file,
  `up`, `down`, and `remove`, and background work in the daemon. Running projects keep the files they started
  with, so this applies from their next start.
