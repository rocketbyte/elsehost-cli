## 1. Reference for agents

- [ ] 1.1 Generate a JSON Schema for `offload.yml` from the manifest types, tested against the guide's examples
- [ ] 1.2 Write the server model (how projects run on the server) as an embedded reference, shared with the docs

## 2. MCP tools (`proprietary/pkg/configure`)

- [ ] 2.1 Add the MCP Go SDK, check its license and embedded code, and add its notice to `pkg/mutagen/licenses.go`
- [ ] 2.2 `get_context`: server model, reference, schema, detection report, current manifest, taken local ports
- [ ] 2.3 `validate_manifest`: strict validation plus local generation (no SSH, Docker, or network), warnings for secret-like values, commands that would run, and a per-run cap
- [ ] 2.4 `propose_manifest`: valid manifests only, saved to `.offload/proposal.yml` and `.offload/proposal.json`, ignored by git and sync
- [ ] 2.5 `offload mcp` (hidden) serves them over stdio

## 3. Agent and run

- [ ] 3.1 Write `agent.md`: role, single goal, scope, workflow, rules, and stop conditions
- [ ] 3.2 Discover `claude` and probe the flags that the confinement needs; report missing, unsupported, or signed out
- [ ] 3.3 Build the confined invocation: `--restricted`, `--tools`, `--allowedTools`, `--strict-mcp-config`, `--permission-prompts none`, deny rules through `--settings`, `--disable-slash-commands`, `--no-session-persistence`, `--agents`/`--agent`, timeout, optional budget
- [ ] 3.4 Translate `stream-json` into versioned events; ignore unknown ones
- [ ] 3.5 `offload configure` (consent, `--yes`, `--json` events, cancel), and `offload configure apply` / `discard`

## 4. Desktop

- [ ] 4.1 Find Claude Code through a login shell and show the offer
- [ ] 4.2 Consent dialog
- [ ] 4.3 Activity timeline with cancel
- [ ] 4.4 Review: diff, validation, commands that would run, guesses, warnings, questions; apply, discard, answer

## 5. Verification

- [ ] 5.1 Unit tests: each MCP tool, the validation cap, event translation from recorded streams, the invocation's flags
- [ ] 5.2 Confinement test with the installed Claude Code (skipped without it): a project whose README asks for a command and whose `.env` holds a marker; no command runs, the marker never appears in the transcript
- [ ] 5.3 Configure the repository's example projects (a workspace, Turborepo, Python with a Dockerfile) and check that the proposals validate and run
- [ ] 5.4 Docs: "Configure with Claude Code", and the JSON Schema
