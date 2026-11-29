# Design

## Context

`offload.yml` is developer-owned. Detection drafts it from files and marks
guesses; strict validation reports problems with locations;
`offload up --dry-run --json` shows what would run. What's missing is
judgment about the code itself. Claude Code has that judgment, and the
developer's installed copy is already signed in. The installed CLI
(2.1.x) provides headless runs (`-p`, `--output-format stream-json`), a
restricted mode that removes code-running tools and the user's own settings
(`--restricted`), built-in tool selection (`--tools`), MCP isolation
(`--strict-mcp-config`), automatic denial of anything that would prompt
(`--permission-prompts none`), explicit tool allow and deny lists
(`--allowedTools`, `--disallowedTools`), custom agents (`--agents`, `--agent`), and no
session persistence (`--no-session-persistence`). `--bare` isn't usable: it
accepts only API keys, not the developer's sign-in.

## Goals / Non-Goals

Goals:

- A correct, validated `offload.yml` for the project, proposed by the
  developer's own Claude Code and applied only by the developer.
- An agent confined to that goal by mechanism, not only by instructions.
- Activity that's easy to follow, in the CLI and the desktop app.
- No credentials handled by Offload; no code, containers, or server touched.

Non-goals:

- Running, testing, or starting the project, or anything on the server.
- Editing any file other than proposing `offload.yml`.
- API-key or hosted modes, and other AI tools (later, behind the same MCP
  tools).
- `devcontainer.json` support.

## Decisions

### 1. The developer's Claude Code, run by the runtime

`offload configure` finds `claude`, starts it as a child process in the
project folder, and translates its output. The desktop app calls the same
command, so the CLI and the app behave the same and the app never depends on
Claude Code's output format. Offload never reads, stores, or passes
credentials: Claude Code uses its own sign-in.

Discovery checks `PATH` and the standard install locations, so that it
also works from the desktop app, which doesn't inherit a login shell's
`PATH` when it's opened from the Dock. Support is decided by probing
`claude --help` for every flag that the confinement needs, not by parsing
version numbers, and a missing or unsupported Claude Code is reported with
what to do. A signed-out Claude Code fails the run with its own message.

### 2. Confinement in layers

Each layer holds on its own; instructions are the last one, not the first.

| Layer | Mechanism |
| --- | --- |
| No commands or code | `--restricted` removes Bash and every code-running tool |
| Only reading tools | `--tools Read,Glob,Grep` |
| Only Offload's tools | `--strict-mcp-config --mcp-config` naming only `offload mcp` |
| No prompts, no escalation | `--allowedTools` names only Offload's three tools; `--permission-prompts none` denies anything else that would ask; `--restricted` refuses bypass |
| No user customizations | `--restricted` ignores user, project, and local settings; `--disable-slash-commands` |
| Project folder only | `--restricted` confines file tools to the working directory |
| No secrets read | `--settings` deny rules: `.env*`, keys and certificates, `.git`, `node_modules`, build output, `.offload/home` |
| No writes | No write tools; the proposal goes through an MCP tool into `.offload/` |
| Bounded run | A wall-clock timeout, a cap on validations (enforced by the MCP server), an optional `--max-budget-usd`, and cancel |
| Nothing kept | `--no-session-persistence` |

The environment passed to `claude` is the developer's, minus variables that
point it at other tools or MCP servers. Nothing in the run can start
containers or reach the server: the MCP tools work only on local files.

### 3. Offload's tools over MCP

`offload mcp` serves three tools over stdio, with the official MCP Go SDK:

- `get_context`: everything the agent needs in one compact document:
  - how a server runs a project (synced to `~/offload/<name>`, mounted at
    `/workspace`, run as the folder's owner, Linux and Docker, ports opened
    only through SSH, generated files, sync ignores, process-compose for
    processes);
  - the manifest reference and its JSON Schema;
  - the detection report, with its steps and guesses;
  - the current `offload.yml`, if there is one;
  - local ports that are taken.
- `validate_manifest(content)`: the same checks as a dry run, entirely
  locally: strict parsing and validation with field paths and lines, then
  generating the Compose file, entrypoint, and session plan. It returns
  problems, warnings (such as a literal value that looks like a secret), and
  the commands the manifest would run.
- `propose_manifest(content, summary, questions)`: accepts only a manifest
  that validates, and saves it with its summary and open questions to
  `.offload/proposal.yml` and `.offload/proposal.json` (ignored by git and
  sync). The last proposal of a run wins.

The server counts validations and refuses more than the cap, telling the
agent to propose its best valid manifest or report what blocks it.

### 4. The agent's prompt is one versioned file

`proprietary/pkg/configure/agent.md` (embedded) defines the agent, passed
with `--agents` and selected with `--agent`:

- Role and single goal: a valid `offload.yml` for this project.
- Scope: read only what's needed to configure (package and lock files,
  workspace and task-runner configs, Dockerfiles and Compose files, framework
  configs, entry points to find ports, `.env.example`); nothing else.
- Workflow: get the context; inspect; draft from the detection report,
  keeping the developer's existing choices; validate until it passes;
  propose with a short summary and open questions.
- Rules:
  - Prefer the manifest's defaults and sandboxes, keeping it minimal.
  - Keep `TODO(offload)` comments where something is still a guess.
  - Never put secret values in the file; reference `env_file`.
  - Never add hooks or commands that the project doesn't need to run.
  - Stop when the proposal is accepted, or when blocked.

The run's user prompt is short and fixed; the project's facts come from
`get_context`, not from the prompt.

### 5. Activity as stable events

The runtime reads Claude Code's `stream-json` output and emits JSON lines
with a small, versioned schema: `{"v":1,"kind":...,"title":...,"detail":...}`.
The kinds are `started`, `read` (a file), `search` (a pattern),
`context`, `validate` (with the problem count), `note` (the agent's text,
trimmed), `proposal`, `finished`, and `error`. The CLI prints them as
readable lines, and the desktop app shows them as a timeline. Unknown Claude
Code events are ignored, so new CLI versions don't break the view.

### 6. Review, then the developer applies it

The proposal is shown as:
- a diff against the current `offload.yml` (or the new file);
- its validation result and the summary;
- the commands it would run: scripts, processes, installs, `before`, and
  hooks, highlighted, since they run on the server;
- guesses, warnings, and open questions.

Applying writes `offload.yml` atomically, keeping a `.bak` copy of the old
one; discarding removes the proposal. Nothing starts: the developer runs the
project when they're ready. Answering open questions starts a new run with
the answers added to its prompt.

### 7. Consent

Before the first run in a project, the app (and the CLI, unless `--yes`)
explains what will happen: Claude Code reads the project except for
secrets, it can't run anything or change files, it uses the developer's
Claude plan, and they review the result. The app offers it when a project
has no manifest, or when the draft has guesses.

## Risks / Trade-offs

- **Claude Code's flags or output change:** flags are probed before each
  run, the event translation ignores what it doesn't know, and a test runs
  against the installed CLI when one is available.
- **Prompt injection from project files:** the agent can't run commands,
  reach the network, or write files. The worst outcome is a bad proposal,
  which is validated, has its commands highlighted, and needs the developer
  to apply it.
- **Quality:** the validator decides what's acceptable, guesses stay marked,
  and the developer reviews it.
- **Cost and time:** the developer's plan pays for it; runs are bounded,
  stream their activity, and can be cancelled.
- **Not every developer has Claude Code:** detection keeps working as
  today, and the MCP tools can serve other agents later.

## Migration Plan

Additive. Without Claude Code, or without consent, nothing changes.
