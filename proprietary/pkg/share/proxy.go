// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

// A shared app is reached through a proxy, unless its public hostname is
// kept. The proxy makes each request look as it does on this computer, which
// is what dev servers expect: Host, and the Origin and Referer of the app's
// own pages, name localhost and the forwarded port, and the forwarding
// headers that would reveal the public address are dropped. Without it,
// dev servers refuse WebSockets and form posts whose Origin is the public
// address (Next.js, webpack, Angular), and redirects to localhost send
// visitors nowhere. Its replies are made to work at the public address:
// redirects and cookies for localhost name the public hostname.
//
// A proxy serves one app port, for any number of shares (a quick link and
// a hostname on a custom domain can share it), so its configuration never
// changes. It's removed when no share uses it (see PruneProxies).

// ProxyImage is the proxy's image, pinned by digest so that it only changes
// with a reviewed Offload release. It runs nginx as a non-root user; its
// index covers linux/amd64 and linux/arm64.
const ProxyImage = "nginxinc/nginx-unprivileged:1.29.8-alpine@sha256:0c79d56aee561a1d81c63f00eee5fb5fe29279560cdc55e91425133104c7fbe6"

// LabelRole is "proxy" on proxies. Proxies have the labels of the app port
// they serve (LabelService, LabelPort, LabelLocalPort) and LabelShare, so that
// removing a project's shares removes them too.
const LabelRole = "dev.offload.role"

// roleProxy is LabelRole's value on proxies.
const roleProxy = "proxy"

// proxyPort is the port proxies listen on, on the project's network.
const proxyPort = 8080

// proxyPrefix starts proxy names.
const proxyPrefix = "offload-proxy-"

// Target is an app port that's shared.
type Target struct {
	// Service and Port are the Compose service and its container port.
	Service string
	Port    uint16
	// LocalPort is the port the project forwards to this computer, which the
	// app sees in Host. Zero if it has none.
	LocalPort uint16
}

// ProxyName returns the name of the proxy of a service's container port.
// Connectors reach it by name, so it's at most 63 characters (one DNS label):
// longer ones are named by a hash.
func ProxyName(project, service string, port uint16) (string, error) {
	if _, err := ContainerName(project, service, port); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s%s-%s-%d", proxyPrefix, project, service, port)
	if len(name) > 63 {
		sum := sha256.Sum256([]byte(project + "\x00" + service + "\x00" + strconv.Itoa(int(port))))
		name = proxyPrefix + hex.EncodeToString(sum[:8])
	}
	return name, nil
}

// ProxyOrigin returns the address connectors send a target's requests to.
func ProxyOrigin(project, service string, port uint16) (string, error) {
	name, err := ProxyName(project, service, port)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("http://%s:%d", name, proxyPort), nil
}

// localOrigin is the origin of the app on this computer.
func localOrigin(localPort uint16) string {
	return "http://" + HostHeader(localPort)
}

// proxyConfiguration returns the proxy's nginx configuration for a target.
// The app's address is resolved for each request with Docker's DNS, so that
// it follows the app's container when it's recreated.
func proxyConfiguration(target Target) string {
	local := localOrigin(target.LocalPort)
	// Redirects to the app on this computer (with or without its port, over
	// HTTP or HTTPS) go to the same path at the public address.
	redirect := `~^https?://(?:localhost|127\.0\.0\.1)(?::` + strconv.Itoa(int(target.LocalPort)) + `)?(/.*)?$`
	if target.LocalPort == 0 {
		redirect = `~^https?://(?:localhost|127\.0\.0\.1)(/.*)?$`
	}
	lines := []string{
		"daemon off;",
		"worker_processes 1;",
		"pid /tmp/nginx.pid;",
		"error_log /dev/stderr warn;",
		"events { worker_connections 4096; }",
		"http {",
		"  access_log off;",
		"  server_tokens off;",
		"  client_body_temp_path /tmp/client_body;",
		"  proxy_temp_path /tmp/proxy;",
		"  fastcgi_temp_path /tmp/fastcgi;",
		"  uwsgi_temp_path /tmp/uwsgi;",
		"  scgi_temp_path /tmp/scgi;",
		"  resolver 127.0.0.11 ipv6=off valid=10s;",
		"  resolver_timeout 5s;",
		`  map $http_upgrade $connection_upgrade { default upgrade; "" close; }`,
		"  server {",
		fmt.Sprintf("    listen %d;", proxyPort),
		// Requests pass unchanged: any size, any header (including ones
		// with underscores, which nginx drops by default), streamed both ways.
		"    client_max_body_size 0;",
		"    large_client_header_buffers 8 64k;",
		"    underscores_in_headers on;",
		"    ignore_invalid_headers off;",
		"    merge_slashes off;",
		"    proxy_http_version 1.1;",
		"    proxy_buffering off;",
		"    proxy_request_buffering off;",
		"    proxy_buffer_size 64k;",
		"    proxy_buffers 8 64k;",
		"    proxy_busy_buffers_size 128k;",
		"    proxy_connect_timeout 10s;",
		"    proxy_read_timeout 1h;",
		"    proxy_send_timeout 1h;",
		"    location / {",
		fmt.Sprintf("      set $app %s;", Origin(target.Service, target.Port)),
		fmt.Sprintf("      set $local %s;", local),
		// The app's own pages send their public origin; other sites keep
		// theirs, so that the app's CORS rules still apply to them.
		"      set $origin $http_origin;",
		`      if ($http_origin = "https://$host") { set $origin $local; }`,
		"      set $referer $http_referer;",
		`      set $referer_host "";`,
		`      set $referer_path "";`,
		`      if ($http_referer ~ "^https://([^/]+)(.*)$") { set $referer_host $1; set $referer_path $2; }`,
		`      if ($referer_host = $host) { set $referer $local$referer_path; }`,
		"      proxy_pass $app;",
		fmt.Sprintf("      proxy_set_header Host %s;", HostHeader(target.LocalPort)),
		"      proxy_set_header Origin $origin;",
		"      proxy_set_header Referer $referer;",
		"      proxy_set_header Upgrade $http_upgrade;",
		"      proxy_set_header Connection $connection_upgrade;",
		`      proxy_set_header X-Forwarded-Host "";`,
		`      proxy_set_header X-Forwarded-Proto "";`,
		`      proxy_set_header X-Forwarded-Port "";`,
		`      proxy_set_header Forwarded "";`,
		"      proxy_redirect " + redirect + " https://$host$1;",
		"      proxy_cookie_domain localhost $host;",
		"    }",
		"  }",
		"}",
	}
	return strings.Join(lines, "\n") + "\n"
}

// proxyLines writes script lines that start a target's proxy on "$network",
// unless it runs (then it joins "$network", which it may have been missing).
// It runs as "$uid:$gid".
func proxyLines(line func(string, ...any), project string, target Target) {
	name, _ := ProxyName(project, target.Service, target.Port)
	line("proxy=%s", name)
	line(`proxy_state=$(docker inspect -f '{{.State.Status}}' "$proxy" 2>/dev/null || true)`)
	line(`if [ "$proxy_state" = running ] || [ "$proxy_state" = restarting ]; then`)
	line(`  docker network connect "$network" "$proxy" >/dev/null 2>&1 || true`)
	line("else")
	line(`  if [ -n "$proxy_state" ]; then docker rm -f "$proxy" >/dev/null; fi`)
	labels := []string{
		LabelShare + "=1",
		LabelRole + "=" + roleProxy,
		LabelProject + "=" + project,
		LabelService + "=" + target.Service,
		LabelPort + "=" + strconv.Itoa(int(target.Port)),
		LabelLocalPort + "=" + strconv.Itoa(int(target.LocalPort)),
	}
	var run strings.Builder
	run.WriteString(`  docker run -d --name "$proxy"`)
	for _, label := range labels {
		run.WriteString(" --label " + shellQuote(label))
	}
	run.WriteString(` \` + "\n" + `    --network "$network" --user "$uid:$gid"`)
	run.WriteString(` \` + "\n" + `    --read-only --tmpfs /tmp:rw,noexec,nosuid,size=16m --cap-drop ALL --security-opt no-new-privileges:true`)
	run.WriteString(` \` + "\n" + `    --memory 64m --cpus 0.5 --pids-limit 64 --restart unless-stopped`)
	run.WriteString(` \` + "\n" + `    --log-driver json-file --log-opt max-size=1m --log-opt max-file=2`)
	// The configuration isn't secret: it's passed as an argument, and
	// written where nginx reads it.
	run.WriteString(` \` + "\n" + `    --entrypoint /bin/sh ` + ProxyImage)
	run.WriteString(` -c 'printf "%s" "$1" >/tmp/nginx.conf && exec nginx -e /dev/stderr -c /tmp/nginx.conf' offload-proxy `)
	run.WriteString(shellQuote(proxyConfiguration(target)))
	run.WriteString(" >/dev/null")
	line("%s", run.String())
	line("fi")
}

// ProxiesScript returns a script that starts the proxies of targets, each on
// the network of its app's running container. It prints "@@proxy <service>
// <port>" for each proxy that runs, and markerProblem with a problem and the
// service for each that couldn't start.
func ProxiesScript(project, directory, composeFile string, targets []Target) (string, error) {
	if err := validateLocation(directory, composeFile); err != nil {
		return "", err
	}
	var script strings.Builder
	line := func(format string, arguments ...any) {
		fmt.Fprintf(&script, format+"\n", arguments...)
	}
	line("set -eu")
	line("cd %s", serverPath(directory))
	line(`uid=$(id -u); gid=$(id -g)`)
	line(`if [ "$uid" = 0 ]; then uid=65532; gid=65532; fi`)
	for _, target := range targets {
		if _, err := ProxyName(project, target.Service, target.Port); err != nil {
			return "", err
		}
		line(`app=$(docker compose -f %s ps -q --status running %s 2>/dev/null | head -n 1)`, shellQuote(composeFile), shellQuote(target.Service))
		line(`network=""`)
		line(`if [ -n "$app" ]; then network=$(docker inspect -f '{{range $key, $value := .NetworkSettings.Networks}}{{println $key}}{{end}}' "$app" | grep -v -x -e host -e none -e '' | head -n 1 || true); fi`)
		line(`if [ -z "$app" ]; then echo "%s %s %s"`, markerProblem, ProblemAppStopped, target.Service)
		line(`elif [ -z "$network" ]; then echo "%s %s %s"`, markerProblem, ProblemNoNetwork, target.Service)
		line("else")
		proxyLines(func(format string, arguments ...any) { line("  "+format, arguments...) }, project, target)
		line(`  echo "@@proxy %s %d"`, target.Service, target.Port)
		line("fi")
	}
	return script.String(), nil
}

// parseProxies reads ProxiesScript's output: the targets whose proxies run,
// and the problems of the others by service.
func parseProxies(output string) (map[string]bool, map[string]string) {
	running := map[string]bool{}
	problems := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		switch {
		case len(fields) == 3 && fields[0] == "@@proxy":
			running[fields[1]+":"+fields[2]] = true
		case len(fields) == 3 && fields[0] == markerProblem:
			problems[fields[2]] = fields[1]
		}
	}
	return running, problems
}

// RemoveProxiesScript returns a script that removes proxies of a project by
// name. It only removes containers that are the project's proxies.
func RemoveProxiesScript(project string, names []string) (string, error) {
	if !namePattern.MatchString(project) {
		return "", fmt.Errorf("unsupported project name %q", project)
	}
	var script strings.Builder
	script.WriteString("set -u\n")
	for _, name := range names {
		if !strings.HasPrefix(name, proxyPrefix) || !namePattern.MatchString(name) {
			return "", fmt.Errorf("%q isn't a proxy", name)
		}
		fmt.Fprintf(&script, `if [ "$(docker inspect -f '{{index .Config.Labels "%s"}}/{{index .Config.Labels "%s"}}' %s 2>/dev/null)" = %s ]; then docker rm -f %s >/dev/null || true; fi`+"\n",
			LabelRole, LabelProject, name, shellQuote(roleProxy+"/"+project), name)
	}
	return script.String(), nil
}

// PruneProxies removes a project's proxies that no share uses, treating the
// hostnames in gone as stopped (their connector may not know yet). It leaves
// them all when it can't tell which are used, such as when a project
// connector's routes can't be read. It's best effort.
func PruneProxies(ctx context.Context, host Host, project string, gone map[string]bool) {
	ctx = context.WithoutCancel(ctx)
	shares, listed, err := list(ctx, host, project)
	if err != nil || len(listed.proxies) == 0 {
		return
	}
	used := map[string]bool{}
	for _, share := range shares {
		if share.Mode == ModeDomain && share.Hostname == "" && !(share.containerState == "running" && share.State == StateStarting) {
			// A project connector whose routes are unknown: it doesn't run,
			// or they couldn't be read.
			return
		}
		if share.Hostname != "" && gone[strings.ToLower(share.Hostname)] {
			continue
		}
		used[targetKey(share.Service, share.Port)] = true
	}
	var unused []string
	for name, target := range listed.proxies {
		if !used[targetKey(target.Service, target.Port)] {
			unused = append(unused, name)
		}
	}
	if len(unused) == 0 {
		return
	}
	if script, err := RemoveProxiesScript(project, unused); err == nil {
		host.Run(ctx, script)
	}
}

// targetKey identifies an app port.
func targetKey(service string, port uint16) string {
	return service + ":" + strconv.Itoa(int(port))
}
