# Security

Please don't report security problems in public issues, pull requests or
discussions. Report them privately, so they can be fixed before anyone else
learns about them.

## Reporting a vulnerability

Use GitHub's private reporting form:
[report a vulnerability](https://github.com/rocketbyte/elsehost-releases/security/advisories/new).
Only the Elsehost maintainers can see the report.

Include what you can:

- the version (`eh version`) and your operating system;
- what an attacker could do, and what they need first (such as access to
  the server, the network, or a shared link);
- steps to reproduce it, or a proof of concept.

Report even when you aren't sure it's a security problem, or your
information is incomplete. We'll investigate it with you.

## What to expect

We'll acknowledge your report as soon as we can and keep you informed while
we work on it. Once a fix is released, we'll publish an advisory, crediting
you if you'd like.

## Scope

This covers the Elsehost CLI (`eh`), its agents and install scripts, and the
Elsehost desktop app. Problems in Mutagen's code that also affect upstream
Mutagen are shared with its maintainers, as responsible disclosure requires.
Problems in Docker, OpenSSH or Cloudflare themselves belong to those projects.

## Supported versions

Security fixes go into the latest release. Until 1.0, update to the latest
version to get them; `eh version` shows yours.
