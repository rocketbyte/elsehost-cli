# Contributing

Thank you for helping improve the Elsehost CLI. This guide explains how
changes are proposed, written and merged.

## Issues and ideas

Report bugs and suggest features in this repository's issues. A good report
says what you ran, what you expected, and what happened instead, with the
output of `eh version` and, when relevant, `eh doctor --json`.

Report security problems privately instead; see [SECURITY.md](SECURITY.md).

## Before you start

Changes to how the CLI behaves (commands, flags, `elsehost.yaml`, generated
files, or what runs on a server) start with an
[OpenSpec](https://github.com/Fission-AI/OpenSpec) proposal in
`openspec/changes/`. It describes the change and the requirements it adds or
modifies, and is archived into `openspec/specs/` once the change ships. Bug
fixes and refactors that keep behavior the same don't need one.

[AGENTS.md](AGENTS.md) describes the repository's structure and conventions
in detail, for people and coding agents alike.

## Pull requests

- Keep each pull request to one change, and describe what it does and how you
  tested it.
- Add or update tests for what you change. Run them with
  `go test -p 1 ./pkg/... ./proprietary/...`; see [BUILDING.md](BUILDING.md).
- Update the user guide ([Running projects](proprietary/docs/running-projects.md))
  and the README when what users see changes.
- Keep backward compatibility: old names and file formats keep working, with a
  notice, until a release removes them on purpose.

### Developer Certificate of Origin

Contributions are accepted under the terms of the
[Developer Certificate of Origin (DCO)](DCO). Sign off every commit with
`git commit -s` to agree to it.

### Code

- Follow [Effective Go](https://go.dev/doc/effective_go) and the
  [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments).
- Run `gofmt` and `go vet`.
- Match the style and structure of the surrounding code.
- Wrap comments at 80 columns, and write them in full sentences.
- Group imports: the standard library first, then other modules.
- New Elsehost features go in `proprietary/`. Keep changes to the Mutagen
  engine in `pkg/` and `cmd/` small, so fixes from upstream Mutagen keep
  applying cleanly.
- Never put secrets, such as tokens, in command lines, environment variables
  of long-lived processes, logs or JSON output.

### Commit messages

Use [Conventional Commits](https://www.conventionalcommits.org/), with no line
longer than 72 characters:

    <type>[optional scope][!]: <description>

Common types are `feat`, `fix`, `docs`, `refactor`, `test`, `perf`, `build`,
`ci`, `deps` and `chore`. Mark a breaking change with `!`. For example:

    fix(share): keep quick links when the connector restarts

    The connector's address was read before Cloudflare assigned it, so a
    restart left the share without one. Read it once the tunnel is up.

    Signed-off-by: Your Name <you@example.com>

## License

By contributing, you agree that your contributions to code outside
`proprietary/` are licensed under the MIT License, and that contributions to
`proprietary/` belong to RotByte SRL. See [LICENSE](LICENSE).
