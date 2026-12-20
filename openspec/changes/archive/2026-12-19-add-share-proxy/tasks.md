# Tasks

## 1. Runtime

- [x] 1.1 Add the proxy: a pinned, hardened nginx container per shared app port, with an immutable configuration that sets Host, rewrites the app's own Origin and Referer, drops forwarding headers, streams any request, and rewrites redirects and cookies. Verify by unit tests, and in Chrome against a Next.js 16 dev server.
- [x] 1.2 Route quick links and custom-domain routes through it, unless the public hostname is kept; list routes to proxies as routes to their apps. Verify by unit tests with the fake host and API.
- [x] 1.3 Remove proxies that no share uses after stops and rollbacks, never when a project connector's routes are unknown. Verify by unit tests.
- [x] 1.4 Add `label` to the dry run's forwards. Verify on a project with processes in a sandbox.
- [x] 1.5 Read listening ports inside containers on Docker Desktop. Verify with `offload up local` on macOS.

## 2. Elsehost

- [x] 2.1 Name ports by process in Open at, the project row, Port forwards, and Public access. Verify in the app.
- [x] 2.2 Open the first port browsers can open; explain ports they refuse; show links that couldn't be opened. Verify in the app and by unit tests.
