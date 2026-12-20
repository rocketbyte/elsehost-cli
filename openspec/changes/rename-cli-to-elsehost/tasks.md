## 1. Runtime

- [x] 1.1 Root command named `eh`; `offload` prints a notice in terminals only
- [x] 1.2 Build and release bundle ship `eh`
- [x] 1.3 Install scripts install `eh` with `elsehost` and `offload`, never replacing another program
- [x] 1.4 Project file lookup: elsehost.yml, elsehost.yaml, offload.yml, offload.yaml; both kinds is an error
- [x] 1.5 New project files are elsehost.yml; messages name the project's own file
- [x] 1.6 Session-format project commands use the same lookup
- [x] 1.7 Global configuration: ~/.elsehost.yml, then ~/.offload.yml
- [x] 1.8 User-facing text and docs say `eh` and `elsehost.yml`
- [x] 1.9 Tests for the lookup, the notice and the command names

## 2. Elsehost (desktop)

- [ ] 2.1 Fetch script and bundled runtime use `eh`
- [ ] 2.2 CLI installation adds `eh`, `elsehost` and keeps its `offload` working
- [ ] 2.3 Runtime lookup finds a terminal's `eh`, `elsehost` or `offload`
- [ ] 2.4 Lock-file watching covers elsehost.yml
- [ ] 2.5 Text says `eh` and `elsehost.yml`

## 3. Verification

- [ ] 3.1 Unit tests in both repositories
- [ ] 3.2 An existing project with offload.yml starts and stops with the new runtime and app
- [x] 3.3 A new project gets elsehost.yml
- [ ] 3.4 Install and upgrade over an existing offload installation
