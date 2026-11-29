## 1. Detection

- [x] 1.1 Find Nx projects by `project.json`, unaffected by workspace exclusions
- [x] 1.2 Confirm plugin-added targets from `nx.json`; skip projects without a dev server
- [x] 1.3 Read serve configurations as environments
- [x] 1.4 Separate ports of apps that share a sandbox

## 2. Manifest and runtime

- [x] 2.1 `environments`, `$OFFLOAD_ENVIRONMENT`, unique service and process names
- [x] 2.2 Per-computer selection and `offload select`, `up --only/--all/--env`
- [x] 2.3 Start only the selection: Compose services, process-compose processes
- [x] 2.4 `offload start`, `stop`, `status` through Compose and process-compose's socket

## 3. Desktop

- [x] 3.1 App checkboxes and environment picker before starting
- [x] 3.2 On/off switches with live state while running

## 4. Verification

- [x] 4.1 Unit tests for detection, selection, and status parsing
- [x] 4.2 Run a selection on a server; start, stop, and restart with another environment
- [x] 4.3 Docs and the configuration agent
