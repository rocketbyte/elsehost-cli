# Tasks

## 1. Manifest package

- [x] 1.1 Create `proprietary/pkg/manifest` with the version 1 types (services, hooks, sync, ports, build, healthcheck) and verify `go build ./proprietary/...` succeeds
- [x] 1.2 Implement strict parsing with line-numbered errors for unknown fields and wrong types, and verify tests cover a misspelled field and a wrong type
- [x] 1.3 Implement validation (version, names, run modes, script-only fields, ports, duplicate local ports, dependencies, cycles, disabled dependencies, paths, compose vs services) collecting all errors with paths, and verify a table-driven test covers each spec scenario
- [x] 1.4 Implement `IsManifest` format detection (top-level `version`) and verify session-format files are not treated as manifests
- [x] 1.5 Implement `Marshal` with a header and `TODO(offload)` line comments by path, and verify the output parses back to an equal manifest

## 2. Stack generation

- [x] 2.1 Create `proprietary/pkg/stack` that turns script services into wrapped Compose services (mount, working dir, entrypoint, command with setup steps, install variables, hardening, `user: root`) and verify by test and by `docker compose config`
- [x] 2.2 Generate image and build services, derived `depends_on` conditions, health checks, loopback ports, escaped env, env files, and named volumes, and verify by test
- [x] 2.3 Generate server hook scripts and the entrypoint (Corepack shims, install stamp, setup steps), and verify by test that commands with quotes and `$` survive
- [x] 2.4 Return the sync ignores the stack needs (`/.offload/home`, session file, lock) plus `sync.ignore`, and verify by test

## 3. Session plan with hooks

- [x] 3.1 Extend `autoconfig` with hook phases (local before_start, server before_start, after_start, before_stop, after_stop), a configurable sync alpha, and tolerant stop hooks, and verify the rendered session file order by test
- [x] 3.2 Keep Compose-file plans and session-format behavior unchanged and verify existing autoconfig tests pass

## 4. Detection as a scaffolder

- [x] 4.1 Change `detect` to return a draft manifest with steps and guesses (shared install service, databases with health checks and volumes, URL env overrides, free local ports), and verify the existing detection scenarios produce equivalent drafts
- [x] 4.2 Remove `offload.config.yml` support and the old generator from `detect`, and verify `go vet ./proprietary/...` and tests pass

## 5. Commands

- [x] 5.1 Rewrite `offload init` to scaffold `offload.yml` (refusing to overwrite without `--force`, replacing managed files from #8), and verify by test in a temp folder
- [x] 5.2 Rewrite `offload detect` to print the draft, steps, and guesses without writing, and add `--json` fields, and verify by test
- [x] 5.3 Rewrite `offload up` for manifests: validate, scaffold when missing, remember the server, write `.offload/`, check ports with service-specific fixes, start, and roll back on failure; and verify a dry run on a sample project
- [x] 5.4 Update `offload down` to stop manifest projects through `.offload/session.yml`, and verify on a running project
- [x] 5.5 Rewrite `offload eject` to write `compose.yaml` and point the manifest at it, and verify `docker compose config` accepts the result
- [x] 5.6 Add `manifest` to `up --dry-run --json` (errors with lines, services, hooks), and verify by test

## 6. Documentation

- [x] 6.1 Rewrite `proprietary/docs/running-projects.md` around the manifest with a complete field reference and examples (script, image, build, monorepo, hooks), and update `proprietary/README.md`; verify every example validates with `offload up --dry-run`

## 7. Desktop app

- [x] 7.1 Add manifest types to `src/shared/types.ts` and replace the config-editing API with create (`offload init`) and open-in-editor actions guarded by the writable-folder check; verify typecheck
- [x] 7.2 Replace the setup card with a manifest view (services with mode, command or image, ports, dependencies; hooks; errors with lines; draft with guesses when no manifest exists), and verify in the running app
- [x] 7.3 Create the manifest when adding a project without one, refresh on window focus, and disable Start while the manifest is invalid; verify in the running app
- [x] 7.4 Update the README and tests; verify `npm test` and `npm run build`

## 8. Integration

- [x] 8.1 Run end to end on a Linux server: scaffold and run a Turborepo with Postgres, a FastAPI app with a `before_start` hook, a build service, and a Compose project with hooks; verify live edits, hooks order, and `offload down`
- [x] 8.2 Run `go test -p 1 ./pkg/... ./proprietary/...` and the CI workflow, and verify they pass

## Workflow follow-up

- Archive the change after both pull requests are merged.
