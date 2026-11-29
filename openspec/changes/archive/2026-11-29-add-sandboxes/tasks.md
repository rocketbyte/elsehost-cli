## 1. Manifest

- [x] 1.1 Parse, validate, and write `processes` in order
- [x] 1.2 Treat a service with processes as a script service

## 2. Execution

- [x] 2.1 Pass processes to the entrypoint as `OFFLOAD_PROCESS_*` variables
- [x] 2.2 Supervise processes: labels, restart with backoff, sessions, stop
- [x] 2.3 Test supervision under dash and macOS sh

## 3. Detection

- [x] 3.1 Merge apps that share a toolchain into a sandbox
- [x] 3.2 Move guesses to the sandbox's fields
- [x] 3.3 Add `--separate-services`

## 4. Output and docs

- [x] 4.1 Show processes in text and JSON output
- [x] 4.2 Document sandboxes
- [x] 4.3 Check local ports on both loopback addresses

## 5. Verification

- [x] 5.1 Run a pnpm workspace and a Turborepo project as sandboxes on a server
