# Tasks

## 1. Runtime: Cloudflare API client

- [ ] 1.1 Add `proprietary/pkg/cloudflare`: a client for the fixed API base URL with bearer auth, no redirects, timeouts, size limits, and plain error messages that never include the token. Verify with `httptest` unit tests, including that the token never appears in errors.
- [ ] 1.2 Add zones, tunnels (find by name, create, token, configuration get/put, connections cleanup, delete), and DNS records (find, create, update, delete). Verify request paths and bodies by unit test.

## 2. Runtime: project tunnels

- [ ] 2.1 Add the project connector (`offload-tunnel-<project>`) script with the same hardening, its labels (tunnel, account, managed), and reuse when it already runs the tunnel. Verify by script unit tests.
- [ ] 2.2 List custom-domain shares from the project connector's routes, with `connector`, `hostname`, and `managed`. Verify by unit test.
- [ ] 2.3 Add the managed flow: zone, tunnel by name, ingress rule merge with catch-all, DNS ownership rules, token, connector, wait. Verify with a fake Cloudflare API and fake host.
- [ ] 2.4 Stop a managed share (rule, record, and the tunnel when it's the last), and a tunnel-token project tunnel. Verify by unit test.
- [ ] 2.5 Make the stop hook and `offload remove` remove the project connector. Verify with the existing hook and remove tests.

## 3. Runtime: commands

- [ ] 3.1 Add `--all`, `--domain`, `--hostname`, `--api-token-file`, and `--api-token-stdin` to `offload share`, and `offload share domains`. Verify target selection and flag validation by unit test.
- [ ] 3.2 Run `gofmt`, `go vet`, and the proprietary tests; build; and on this computer share two ports as Quick links with `--all`, stop one, and stop all.

## 4. Desktop

- [ ] 4.1 Store Cloudflare accounts (API tokens, with their domains from `share domains`) next to tunnel tokens. Verify by unit test with a fake cipher.
- [ ] 4.2 Serialize share actions per project; add Share all, and stopping managed shares with their account's token. Verify by typecheck and unit tests.
- [ ] 4.3 Rename the tab to Public access, add Share all and the custom domain flow (account and domain, editable subdomain, or tunnel), and per-connector traffic. Verify in the running app.
- [ ] 4.4 Run `npm run typecheck`, `npm test`, and `npm run build`.

## 5. Docs and release

- [ ] 5.1 Document project tunnels, connecting a Cloudflare account (the token's permissions), Share all, and what happens when a project stops.
- [ ] 5.2 Validate with `openspec validate --strict`, check off the tasks, and archive the change.
