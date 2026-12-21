# Building

The Elsehost CLI ships with agent binaries: small programs that it copies to
servers and runs there for file sync and port forwarding. A build compiles
the CLI for this platform and the agents for the platforms it connects to,
and bundles the agents next to the CLI. That's why `go install` gives an
incomplete installation: build with the build script, or install a release
(see the [README](README.md#installation)).

## Requirements

- Go, the version in [`go.mod`](go.mod) or newer.
- On macOS, the Xcode command line tools: macOS binaries use cgo for
  file-system events.
- Docker, for the tests and for trying projects on this computer.

## Building

    go run scripts/build.go --mode=local
    build/eh version

The build script has four modes:

| Mode | Builds |
| --- | --- |
| `local` | The CLI and agents for this platform only. The quickest, for development. |
| `slim` (default) | The CLI for this platform, and agents for the common platforms used in testing. |
| `release` | The CLI and agents for every platform, packaged as release bundles. |
| `release-slim` | Release bundles for a small set of platforms. |

Release modes run only on macOS, because the macOS binaries need cgo. In
release modes, `--cli-platforms` and `--agent-platforms` limit what's built
(for example `linux_amd64,darwin_arm64`), and `--macos-codesign-identity`
signs the macOS binaries for notarization. Run
`go run scripts/build.go --help` for details.

Everything goes in `build/`. The build for this platform is also copied to
the top of `build/`, as `build/eh` and the agent bundle next to it, so the CLI
runs from there.

To try a build in the desktop app, run `npm run runtime` in
`elsehost-desktop`, which copies `../elsehost-cli/build` into the app.

## Testing

    go test -p 1 ./pkg/... ./proprietary/...
    go vet ./pkg/... ./proprietary/...

Tests that use the daemon take its lock. If an Elsehost daemon is running on
this computer, point the tests at an empty data folder so they don't touch
it:

    MUTAGEN_DATA_DIRECTORY="$(mktemp -d)" go test -p 1 ./pkg/... ./proprietary/...

Some tests run only when Docker is available, and skip otherwise.

## Releases

Releases are built by `.github/workflows/release.yml` when a tag is pushed.
To cut one:

1. Set the version in `pkg/mutagen/version.go`, with `VersionTag` empty
   (or a pre-release tag such as `beta1`, never `dev`).
2. Commit, then tag the commit with the matching version, for example
   `git tag v0.19.0 && git push origin v0.19.0`.

The workflow refuses tags that don't match the source version. On macOS it
builds a release bundle (the CLI and the agent bundle) for each platform
people install the CLI on, with agents for the platforms people run projects
on (`CLI_PLATFORMS` and `AGENT_PLATFORMS` in the workflow; `scripts/build.go`
takes them as `--cli-platforms` and `--agent-platforms`). It writes
`SHA256SUMS` and publishes the bundles, with `scripts/install/install.sh` and
`install.ps1`, to this repository's release and to the public
[rocketbyte/offload-releases](https://github.com/rocketbyte/offload-releases)
repository, from which people install the CLI on its own:

    curl -fsSL https://github.com/rocketbyte/offload-releases/releases/latest/download/install.sh | sh

The Elsehost desktop app bundles the runtime from the same public release.
Publishing there needs the `CLI_RELEASES_TOKEN` secret (Contents: read and
write on that repository). macOS binaries are signed when the
`MACOS_CERTIFICATE_P12_BASE64`, `MACOS_CERTIFICATE_PASSWORD`, and
`MACOS_CODESIGN_IDENTITY` secrets are set. Running the workflow manually
builds the bundles without publishing them; tick "upload" to get them as a
one-day artifact.

To support another platform, add it to the workflow's lists (and, for
agents, to the desktop app's `elsehost.agentPlatforms`).

## Protocol Buffers code generation

The daemon's API and the sync and forwarding protocols are defined in `.proto`
files. The Go code generated from them is committed, so building needs no
Protocol Buffers compiler. After changing a `.proto` file, regenerate it:

    go generate ./pkg/...

This needs `protoc` on your `PATH`. Use the version named at the top of the
generated `*.pb.go` files, so unrelated files don't change. The Go generators
are built by `go generate` itself, from the versions in `go.mod`.
