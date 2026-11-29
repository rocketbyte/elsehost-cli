## Why

Detection reads files, so it can't know what only the code says: ports that
apps choose at runtime, start commands hidden behind scripts, which apps
belong in one sandbox, or what a project needs before it starts. Developers
fill those gaps by hand from `TODO(offload)` guesses. Many of them already
have Claude Code installed and signed in. Offload can ask their own Claude
Code to finish the configuration, without ever holding their credentials,
running their code, or starting containers.

## What Changes

- `offload configure` runs the developer's installed Claude Code headless in
  the project folder, as a confined agent whose only goal is a valid
  `offload.yml`. It can read the project (except secrets) and call Offload's
  own tools; it can't run commands, use the network, or write files.
- Offload serves those tools over MCP (`offload mcp`, stdio): the context the
  agent needs (how the server runs projects, the manifest reference and JSON
  Schema, the detection report, and the current manifest), a validator that
  does the same checks as a dry run without touching the server, and a
  proposal tool that accepts only a valid manifest.
- The agent's prompt is a versioned file in the runtime, the single source
  of its scope, workflow, and limits.
- The run's activity streams as a small, stable event format that the CLI
  prints and the desktop app shows as a readable timeline.
- The proposal is never applied on its own: the developer reviews a diff,
  with the commands it would run highlighted, and applies or discards it.
  Nothing starts until the developer runs the project.
- The desktop app finds Claude Code, asks the developer before using it, and
  shows the run and the review.

## Impact

- New `proprietary/pkg/configure` (agent prompt, MCP tools, run, events) and
  the `configure` and `mcp` commands in `proprietary/cmd/offloadcli`.
- New dependency: the official MCP Go SDK
  (`github.com/modelcontextprotocol/go-sdk`, MIT and Apache-2.0), with its
  notice in `pkg/mutagen/licenses.go`.
- A JSON Schema for `offload.yml`, published with the docs.
- Desktop: discovery, consent, activity timeline, and review.
- Uses the developer's Claude plan; Offload stores no credentials.
