# Share on your domain the way Cloudflare recommends, and share everything at once

## Why

Sharing on your own domain runs one tunnel per shared port, so three APIs need
three tunnels and three tokens, and Elsehost can't add or remove a hostname
without the developer editing the Cloudflare dashboard. Cloudflare's model is
one tunnel per environment, carrying many public hostnames through ingress
rules, with proxied CNAME records pointing at the tunnel. Developers also want
one action that shares every running port of a project, for demos.

## What changes

- **Project tunnels.** Sharing on your domain uses one remotely-managed tunnel
  and one connector per project on its host. Each shared port is one public
  hostname (an ingress rule) of that tunnel. Quick links stay one connector
  per port, because Cloudflare gives each quick tunnel process one address.
- **Connect a Cloudflare account (recommended).** With a Cloudflare API token
  limited to Cloudflare Tunnel Edit, DNS Edit, and Zone Read, `offload share`
  creates the project's tunnel, adds and removes its routes, and creates and
  deletes the proxied DNS records itself: no dashboard steps, and real
  per-port start and stop. It never changes DNS records it didn't create.
- **Tunnel token (advanced).** A tunnel token still works: the project's
  connector runs that tunnel, and every hostname the developer routed in the
  dashboard to one of the project's services is listed as a share.
- **Share all.** `offload share --all` shares every port the running project
  forwards, in one step (one tunnel update and one connector on a domain).
  The app offers Share all next to Stop sharing all.
- **Naming.** The app calls the place where this lives *Public access*, the
  action *Share* / *Share all* / *Stop sharing*, the modes *Quick link* and
  *Custom domain*, and the ways to connect a custom domain *Cloudflare
  account* and *Tunnel token*.

## Out of scope

- Cloudflare Access applications (documented, not automated).
- Connector replicas across hosts, load balancers, and token rotation.
- Multi-level subdomains (they need Cloudflare's Advanced Certificates).
- Restoring domain shares automatically when a stopped project starts again.

## Impact

- Runtime: new `proprietary/pkg/cloudflare` API client; `pkg/share` (project
  connector, routes, Share all); `offload share` flags `--all`, `--domain`,
  `--hostname`, `--api-token-file`, `--api-token-stdin`, and the command
  `offload share domains`.
- Desktop: Cloudflare accounts in the token store, Share all, the Public
  access tab, and the custom domain flow.
