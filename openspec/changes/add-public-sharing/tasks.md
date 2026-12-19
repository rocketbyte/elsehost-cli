# Tasks

## 1. Runtime: the local host

- [ ] 1.1 Add `remote.Local`, `remote.IsLocal`, and local execution in `remote.Run` (`/bin/sh -s`). Verify with a unit test that runs a script locally.
- [ ] 1.2 Add `remote.Dial`: `ssh -W` for servers and `net.Dial` for local. Verify with a unit test against a local listener.
- [ ] 1.3 In `autoconfig`, accept `local`. Render `sh -c` instead of `ssh <server>`, use a local sync beta, and create no forward sessions. Verify that the rendered file loads as a project file in tests.
- [ ] 1.4 Make `summarizeProjectFile` read `local` back from a local sync beta, and make `reconnect` skip it. Verify by test.
- [ ] 1.5 In `doctor`, use "This computer" names, accept macOS and Linux, skip the server-port probe, and refuse on Windows. Verify by test.
- [ ] 1.6 End to end: `offload up local`, open the port, `offload down`, and `offload remove --yes` on this computer.

## 2. Runtime: the share package

- [ ] 2.1 Add `proprietary/pkg/share` with the pinned image, names, labels, and the start script (network lookup, hardening flags, token file). Verify with a unit test of the script: flags present, no token in argv or env, and values quoted.
- [ ] 2.2 Add token parsing and validation, plus a redaction helper. Verify with unit tests for good and bad tokens.
- [ ] 2.3 Add Prometheus text parsing and a `Metrics` summary. Verify with a unit test on captured cloudflared output.
- [ ] 2.4 Add `/quicktunnel` and `/config` parsing and matching Your domain hostnames to the origin. Verify by unit test.
- [ ] 2.5 Add list parsing from `docker ps` labels and state derivation (live, starting, app-stopped, error). Verify by unit test.
- [ ] 2.6 Add the stop and cleanup scripts. Verify by unit test.

## 3. Runtime: commands and lifecycle

- [ ] 3.1 Add `offload share <target>` with `--token-file`, `--token-stdin`, and `--json`. It resolves the target from the prepared plan and waits for ready and a URL, then rolls back on failure. Verify with target-resolution unit tests.
- [ ] 3.2 Add `offload share list`, `share stop <name|port>|--all`, and `share metrics`, each with `--json`. Verify with `--help` and unit tests of their output.
- [ ] 3.3 Remove shares and tokens in the session file's stop hook. Verify with the hooks order test.
- [ ] 3.4 Make `offload remove` list and delete `dev.offload.project` containers. Verify with the remove script test.
- [ ] 3.5 Run `gofmt`, `go vet ./proprietary/...`, and `go test -p 1 ./pkg/... ./proprietary/...`, and build with `go run scripts/build.go --mode=local`.
- [ ] 3.6 End to end on this computer: share a port as a Quick link, fetch the URL, check metrics, stop the share, share again, run `down`, and confirm no containers or tokens remain.

## 4. Desktop: hosts and types

- [ ] 4.1 Add `Host.kind`, state version 3 with migration, and the shared share types. Verify with a migration unit test.
- [ ] 4.2 Make main-process host handling use `local` for This computer: checks, inspect, and no SSH aliases or routes. Verify by typecheck and the hosts tests.
- [ ] 4.3 Add "This computer" to Add host, and hide connection editing for it. Verify in the running app.

## 5. Desktop: sharing

- [ ] 5.1 Add a token store using `safeStorage` in the main process, with the IPC `tokens:*`. Verify by unit test of the store format with a fake cipher.
- [ ] 5.2 Add the IPC `shares:*` with argument validation. Runtime calls pass tokens on stdin. Verify by typecheck.
- [ ] 5.3 Add share polling and runtime capability detection in `live.ts`. Verify that sharing is hidden with an old runtime.
- [ ] 5.4 Build the UI:
  - the Share panel
  - the shared port chip with Copy, Open, and Stop
  - "Stop sharing all"
  - the Sharing tab with metrics
  - Settings → Cloudflare

  Verify in the running app.
- [ ] 5.5 Run `npm run typecheck`, `npm test`, and `npm run build`.

## 6. Release

- [ ] 6.1 Update the runtime README and docs: sharing, Cloudflare Access advice, and the local host.
- [ ] 6.2 Bump Elsehost to 0.5.0 and bundle the runtime build.
- [ ] 6.3 Run the app end to end on This computer: start a project, share a port, open the URL, stop the share, and stop the project.
- [ ] 6.4 Validate the change with `openspec validate --strict` and archive it.
