# Design

## Topology

| Mode | Connector | Container | Addresses |
|---|---|---|---|
| Quick link | one per shared port | `offload-share-<project>-<service>-<port>` | one random `trycloudflare.com` hostname |
| Custom domain | one per project on its host | `offload-tunnel-<project>` | one hostname per shared port, routed by the tunnel's ingress rules |

The project connector keeps the hardening of quick-link connectors (pinned
image, non-root, read-only, no capabilities, limits, loopback-only metrics,
token in a read-only file). It joins the network of the project's first
running service, which is the Compose project's default network for normal
projects, so every service's name resolves. A service on another network
reports a clear error.

A remotely-managed tunnel receives configuration changes from Cloudflare while
it runs, so adding or removing a hostname never restarts the connector or
interrupts other hostnames.

## Cloudflare account mode

The CLI talks to `https://api.cloudflare.com/client/v4` with the API token as
a bearer token (never in a URL, log, or error). The client:
- only talks to that base URL, refuses redirects, and bounds time (30 s per
  request) and response size (4 MiB);
- sends `User-Agent: offload/<version>`;
- maps Cloudflare's error envelope to plain messages, naming the missing
  permission on 403.

Sharing a port on `example.com`:

1. Find the zone (`GET /zones?name=`, active zones only). Its account is the
   tunnel's account.
2. Find the project's tunnel by name (`GET /accounts/{a}/cfd_tunnel?name=&is_deleted=false`),
   or create it with `config_src: cloudflare`. The name is
   `offload-<project>-<id>`, where `<id>` is 8 hex characters of a hash of the
   host's user and hostname, so the same project on two hosts gets two tunnels
   and a re-share on the same host reuses its tunnel.
3. Read the tunnel configuration, replace or add the rule
   `{hostname, service: http://<service>:<port>, originRequest: {httpHostHeader: "localhost:<localPort>"}}`
   (no host header with `--keep-host`), keep the other rules, end with the
   catch-all `http_status:404`, and write it back.
4. Make sure `hostname` has a proxied CNAME to `<tunnel>.cfargotunnel.com`. A
   record Offload created (its comment starts with `offload:`) is updated if it
   points elsewhere; any other record at that name stops the share with an
   error, and nothing is changed.
5. Fetch the tunnel token and start (or keep) the project connector with it.
6. Wait until the connector serves the hostname (its `/config` lists it) and
   the name resolves through Cloudflare DNS.

Hostnames default to `<label>-<project>.<domain>` (one label under the zone,
which Cloudflare's Universal SSL covers); a custom `--hostname` must also be
one label under the zone.

Stopping a port removes its rule and its DNS record (only if Offload created
it and it points at this tunnel). When the last rule goes, the connector stops,
its token is deleted from the host, and the tunnel is deleted (after its
connections are cleaned up), so nothing is left in the account.

Stopping or removing the project without the API token (its stop hook runs on
the host) removes the connector and token only: the routes and DNS records
stay, show Cloudflare's "tunnel offline" error, and come back when shared
again. `offload share stop --all` with the token removes them.

Permissions: Account · Cloudflare Tunnel · Edit, Zone · DNS · Edit,
Zone · Zone · Read, limited to the zones the developer chooses.
`offload share domains` lists the zones the token can use and checks the
tunnel permission, so problems show up when the token is saved.

## Tunnel token mode

The project connector runs the developer's tunnel. Shares are the tunnel's
ingress rules whose service is one of the project's forwarded
`http://<service>:<port>` origins. Sharing a port that has no rule fails with
the Service value to set in the dashboard (the connector is kept if it serves
other ports). Single ports can't be stopped (their routes live in the
dashboard); stopping all stops the connector.

## Listing and metrics

`share list` lists quick links per connector, and custom-domain shares per
matching route of the project connector, each with `connector`, `hostname`,
and `managed`. Metrics are per connector: one card per quick link, and one for
the project tunnel (Cloudflare's connector metrics aren't split by hostname).

## Share all

`offload share --all` shares each forwarded port of running services. Quick
links start two at a time (Cloudflare rate-limits quick tunnels); a custom
domain does one configuration write and one connector for all ports. Ports
that fail are reported next to those that succeeded (`problems` in JSON), and
the command fails only when none could be shared.

## Desktop

- Settings → Cloudflare lists *Accounts* (API tokens, with the domains they
  can use) and *Tunnels* (tunnel tokens). Both are encrypted with the
  operating system's storage and never reach the renderer.
- Share dialog: *Quick link* or *Custom domain*; for a custom domain, pick a
  connected account's domain and edit the subdomain (prefilled), or a tunnel.
- *Public access* tab: ports with their public URL, Share / Share all /
  Stop sharing all, and traffic per connector.
- Project calls are serialized per project in the main process, so two
  actions can't race on the tunnel configuration.
