## Where the settings live

One file in Elsehost's data folder on this computer, readable only by its
user. The commands are never read from a project: a cloned repository must not
be able to choose what runs on a developer's computer.

They're kept per server name, as it's passed to `eh up`, so the CLI and the
app (which passes the same name) share them.

## Running the commands

Both run on this computer, in the system shell, as the hooks marked `local`
do. The server's name is in `ELSEHOST_SERVER` instead of being pasted into the
command, so a name can't change what runs. The app hands settings over on
standard input, which keeps the commands out of process lists.

## Is it on?

A server is on when it answers over SSH. No answer means off. A server that
answers but refuses the login (or whose host key isn't trusted) is on, and the
refusal is reported instead of running the turn-on command.

After turning on, Elsehost waits for SSH and then for Docker, since a server
that booted accepts logins before Docker is ready.

After turning off, it waits until the server stops answering. A command such
as `ssh server sudo systemctl suspend` often fails because its connection is
cut, so what decides is whether the server went away.

## Is it in use?

The server is asked which containers run from Elsehost's folder of projects,
so projects started from other computers count too. Syncs from this computer
count as well, which covers projects that don't use containers from that
folder. If the check fails, the server stays on.

A project that is starting has no containers yet. `eh up` therefore holds a
lock file for its server until the project has started, which counts as use.
Turning on and off take turns on a second lock, so starting a project while
its server is being turned off waits, and then turns it on again.

## The schedule

The daemon compares the clock with the schedule twice a minute. A time that
passed while the computer slept still counts for an hour.
