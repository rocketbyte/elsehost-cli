## Why

`eh configure` runs the developer's Claude Code headless with whatever
sign-in it has, which is often a Claude Pro or Max subscription. Anthropic's
terms say developers building products that use Claude "should use API key
authentication", don't allow third parties to "route requests through Free,
Pro, Max, or Ultra plan credentials on behalf of their users", and the
consumer terms don't allow scripted use except with an API key. A paid
product shouldn't depend on that grey area.

## What Changes

- **BREAKING** `eh configure` runs Claude Code with the developer's own
  Anthropic API key, read from a file (`--api-key-file`) or standard input
  (`--api-key-stdin`), never from arguments. Without one it stops and says
  how to create one.
- The key is given only to that Claude Code process, as `ANTHROPIC_API_KEY`;
  subscription credentials (`CLAUDE_CODE_OAUTH_TOKEN`) are removed from its
  environment, and a subscription token passed as the key is refused.
- The desktop app asks for the key, keeps it encrypted by the operating
  system (or not at all), and hands it to the CLI on standard input. Usage is
  billed to the developer's Anthropic account, and the app says so.

## Impact

- Specs: ai-configuration, desktop-project-configuration.
- Code: proprietary/pkg/configure, proprietary/cmd/offloadcli/configure.go;
  elsehost-desktop's configure flow and a new key store.
- Developers who used `eh configure` with a subscription need an API key.
