## 1. Reference for agents

- [x] 1.1 Write a JSON Schema for `offload.yml`, with a test that keeps it in step with the manifest types
- [x] 1.2 Embed the running-projects guide (how projects run on the server) as the agents' reference, so that it's the same as the docs

## 2. MCP tools (`proprietary/pkg/configure`)

- [x] 2.1 Add the MCP Go SDK, check its license and embedded code, and add its notice to `pkg/mutagen/licenses.go`
- [x] 2.2 `get_context`: server model, reference, schema, detection report, current manifest, taken local ports
- [x] 2.3 `validate_manifest`: strict validation plus local generation (no SSH, Docker, or network), warnings for secret-like values, commands that would run, and a per-run cap
- [x] 2.4 `propose_manifest`: valid manifests only, saved to `.offload/proposal.yml` and `.offload/proposal.json`, ignored by git and sync
- [x] 2.5 `offload mcp` (hidden) serves them over stdio

## 3. Agent and run

- [x] 3.1 Write `agent.md`: role, single goal, scope, workflow, rules, and stop conditions
- [x] 3.2 Discover `claude` and probe the flags that the confinement needs; report missing or unsupported (a signed-out one fails the run with its own message)
- [x] 3.3 Build the confined invocation: `--restricted`, `--tools`, `--allowedTools`, `--strict-mcp-config`, `--permission-prompts none`, deny rules through `--settings`, `--disable-slash-commands`, `--no-session-persistence`, `--agents`/`--agent`, timeout, optional budget
- [x] 3.4 Translate `stream-json` into versioned events; ignore unknown ones
- [x] 3.5 `offload configure` (consent, `--yes`, `--json` events, cancel), and `offload configure apply` / `discard`

## 4. Desktop

- [x] 4.1 Find Claude Code (through the runtime: on PATH and in its install locations) and show the offer
- [x] 4.2 Consent dialog
- [x] 4.3 Activity timeline with cancel
- [x] 4.4 Review: diff, validation, commands that would run, guesses, warnings, questions; apply, discard, answer

## 5. Verification

- [x] 5.1 Unit tests: each MCP tool, the validation cap, event translation from recorded streams, the invocation's flags
- [x] 5.2 Confinement test with the installed Claude Code (skipped without it): a project whose README asks for a command and whose `.env` holds a marker; no command runs, the marker never appears in the transcript
- [x] 5.3 Configure example projects (a pnpm workspace, Turborepo with Postgres, Python with a Dockerfile and Redis) and check that the proposals validate; run one on a server
- [x] 5.4 Docs: "Configuring with Claude Code", the event format, and the proposal files
