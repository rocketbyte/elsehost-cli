// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// State is how a share is doing.
type State string

const (
	// StateStarting means the connector runs but has no public URL yet.
	StateStarting State = "starting"
	// StateLive means the share serves its app on the internet.
	StateLive State = "live"
	// StateAppStopped means the connector runs, but the app it shares
	// doesn't, so visitors get an error from Cloudflare.
	StateAppStopped State = "app-stopped"
	// StateError means the connector isn't running or keeps restarting.
	StateError State = "error"
)

// Share is a running share: a quick link's connector, or one public hostname
// of the project's tunnel.
type Share struct {
	// Name identifies the share: a quick link's connector name, or a custom
	// domain's hostname.
	Name string `json:"name"`
	// Connector is the connector container that serves the share. A project's
	// custom-domain shares have one connector.
	Connector string `json:"connector"`
	// Hostname is the public hostname of a custom-domain share.
	Hostname string `json:"hostname,omitempty"`
	// Managed indicates that Offload manages the share's route and DNS
	// record through the Cloudflare API; otherwise it's set in the dashboard.
	Managed bool `json:"managed,omitempty"`
	// Account is the Cloudflare account of a managed share's tunnel.
	Account string `json:"account,omitempty"`
	// Service and Port are the shared app and its container port.
	Service string `json:"service"`
	Port    uint16 `json:"port"`
	// LocalPort is the port the project forwards to this computer, if any.
	LocalPort uint16 `json:"localPort,omitempty"`
	// Mode is how the port is shared.
	Mode Mode `json:"mode"`
	// TunnelID is the Cloudflare tunnel, for ModeDomain.
	TunnelID string `json:"tunnelId,omitempty"`
	// URLs are the public addresses. A quick link has one.
	URLs []string `json:"urls"`
	// State is how the share is doing, and Detail explains it.
	State  State  `json:"state"`
	Detail string `json:"detail,omitempty"`
	// StartedAt is when the connector was created.
	StartedAt time.Time `json:"startedAt"`
	// MetricsAddress is the host address of the connector's metrics
	// server; it's only reachable from the host.
	MetricsAddress string `json:"-"`
	// containerState is Docker's state of the connector.
	containerState string
}

// ListScript returns a script that describes a project's connectors, one
// line each ("@@share <json>"); the services of the project that run
// ("@@running <service>"); and the latest quick link of each quick-link
// connector, from its log ("@@url <name> <url>"), all in one round trip.
func ListScript(project string) (string, error) {
	if !namePattern.MatchString(project) {
		return "", fmt.Errorf("unsupported project name %q", project)
	}
	format := `{"name":{{json .Names}},"state":{{json .State}},"status":{{json .Status}},"created":{{json .CreatedAt}},"ports":{{json .Ports}},` +
		`"service":{{json (.Label "` + LabelService + `")}},"port":{{json (.Label "` + LabelPort + `")}},` +
		`"localPort":{{json (.Label "` + LabelLocalPort + `")}},"mode":{{json (.Label "` + LabelMode + `")}},` +
		`"tunnel":{{json (.Label "` + LabelTunnel + `")}},"managed":{{json (.Label "` + LabelManaged + `")}},` +
		`"account":{{json (.Label "` + LabelAccount + `")}},"role":{{json (.Label "` + LabelRole + `")}}}`
	var script strings.Builder
	script.WriteString("set -u\n")
	fmt.Fprintf(&script, "docker ps -a %s --format %s | sed 's/^/@@share /'\n", projectFilter(project), shellQuote(format))
	fmt.Fprintf(&script, "docker ps --filter label=com.docker.compose.project=%s --filter status=running --format '{{.Label \"com.docker.compose.service\"}}' | sed 's/^/@@running /'\n", project)
	fmt.Fprintf(&script, "for name in $(docker ps -a %s --filter label=%s=%s --format '{{.Names}}'); do\n", projectFilter(project), LabelMode, ModeQuick)
	script.WriteString("  url=$(docker logs --tail 400 \"$name\" 2>&1 | grep -o 'https://[a-z0-9-]*\\.trycloudflare\\.com' | tail -n 1)\n")
	script.WriteString("  if [ -n \"$url\" ]; then echo \"@@url $name $url\"; fi\n")
	script.WriteString("done\n")
	return script.String(), nil
}

// listedContainer is one "@@share" line.
type listedContainer struct {
	Name      string `json:"name"`
	State     string `json:"state"`
	Status    string `json:"status"`
	Created   string `json:"created"`
	Ports     string `json:"ports"`
	Service   string `json:"service"`
	Port      string `json:"port"`
	LocalPort string `json:"localPort"`
	Mode      string `json:"mode"`
	Tunnel    string `json:"tunnel"`
	Managed   string `json:"managed"`
	Account   string `json:"account"`
	Role      string `json:"role"`
}

// listing is what ListScript reported.
type listing struct {
	// shares are the quick links, and one share per project connector
	// (without routes yet).
	shares []*Share
	// running are the project's services that run.
	running map[string]bool
	// proxies are the project's proxies by name.
	proxies map[string]Target
}

// quickURLPattern matches quick links.
var quickURLPattern = regexp.MustCompile(`^https://[a-z0-9-]+\.trycloudflare\.com$`)

// metricsPortPattern finds the metrics server's host address in "docker ps"
// ports, such as "127.0.0.1:55012->20241/tcp".
var metricsPortPattern = regexp.MustCompile(`((?:127\.0\.0\.1|\[::1\]):\d+)->` + strconv.Itoa(metricsPort) + `/tcp`)

// ParseList reads ListScript's output. Shares are sorted by local port,
// then name. Quick links come from the connectors' logs. A project connector
// is one share until its routes are read (see List).
func ParseList(output string) []*Share {
	return parseListing(output).shares
}

func parseListing(output string) *listing {
	running := make(map[string]bool)
	urls := make(map[string]string)
	var shares []*Share
	proxies := make(map[string]Target)
	for _, line := range strings.Split(output, "\n") {
		marker, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch marker {
		case "@@running":
			running[strings.TrimSpace(rest)] = true
		case "@@url":
			name, url, _ := strings.Cut(strings.TrimSpace(rest), " ")
			if quickURLPattern.MatchString(url) {
				urls[name] = url
			}
		case "@@share":
			var listed listedContainer
			if json.Unmarshal([]byte(rest), &listed) != nil || listed.Name == "" {
				continue
			}
			port, _ := strconv.ParseUint(listed.Port, 10, 16)
			local, _ := strconv.ParseUint(listed.LocalPort, 10, 16)
			if listed.Role == roleProxy {
				proxies[listed.Name] = Target{Service: listed.Service, Port: uint16(port), LocalPort: uint16(local)}
				continue
			}
			share := &Share{
				Name:           listed.Name,
				Connector:      listed.Name,
				Managed:        listed.Managed == "1",
				Account:        listed.Account,
				Service:        listed.Service,
				Port:           uint16(port),
				LocalPort:      uint16(local),
				Mode:           Mode(listed.Mode),
				TunnelID:       listed.Tunnel,
				URLs:           []string{},
				StartedAt:      parseDockerTime(listed.Created),
				containerState: listed.State,
				Detail:         listed.Status,
			}
			if match := metricsPortPattern.FindStringSubmatch(listed.Ports); match != nil {
				share.MetricsAddress = metricsAddress(match[1])
			}
			shares = append(shares, share)
		}
	}
	for _, share := range shares {
		if url := urls[share.Name]; url != "" && share.Mode == ModeQuick {
			share.URLs = []string{url}
		}
		share.State, share.Detail = share.derivedState(running[share.Service])
	}
	sort.Slice(shares, func(i, j int) bool {
		if shares[i].LocalPort != shares[j].LocalPort {
			return shares[i].LocalPort < shares[j].LocalPort
		}
		return shares[i].Name < shares[j].Name
	})
	return &listing{shares: shares, running: running, proxies: proxies}
}

// routeShares turns a project connector's routes into one share each. Routes
// to a proxy are routes to the app port it serves. A connector without routes
// yet stays one share, starting.
func routeShares(connector *Share, routes []Route, running func(service string) bool, proxies map[string]Target) []*Share {
	var shares []*Share
	for _, route := range routes {
		service, port, ok := parseOrigin(route.Service)
		if !ok || strings.Contains(route.Hostname, "*") {
			continue
		}
		share := *connector
		if target, isProxy := proxies[service]; isProxy && port == proxyPort {
			service, port = target.Service, target.Port
			share.LocalPort = target.LocalPort
		}
		share.Name = route.Hostname
		share.Hostname = route.Hostname
		share.Service = service
		share.Port = port
		share.URLs = []string{"https://" + route.Hostname}
		share.State, share.Detail = share.derivedState(running(service))
		if share.State == StateAppStopped && port == proxyPort && strings.HasPrefix(service, proxyPrefix) {
			// The app may well run: what's gone is its proxy.
			share.Detail = "The project restarted after this was shared, so the link shows an error. Share the app again, or stop the link."
		}
		shares = append(shares, &share)
	}
	if len(shares) == 0 {
		placeholder := *connector
		placeholder.URLs = []string{}
		if placeholder.State == StateLive {
			placeholder.State, placeholder.Detail = StateStarting, "The tunnel has no public hostnames for this project's services yet."
		}
		shares = append(shares, &placeholder)
	}
	return shares
}

// parseOrigin reads a route's service, such as "http://web:5173", as a
// service name and port.
func parseOrigin(origin string) (string, uint16, bool) {
	rest, ok := strings.CutPrefix(strings.ToLower(strings.TrimRight(origin, "/")), "http://")
	if !ok {
		if rest, ok = strings.CutPrefix(strings.ToLower(strings.TrimRight(origin, "/")), "https://"); !ok {
			return "", 0, false
		}
	}
	host, portText, found := strings.Cut(rest, ":")
	if !found || !namePattern.MatchString(host) {
		return "", 0, false
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return "", 0, false
	}
	return host, uint16(port), true
}

// derivedState works out a share's state from its connector's state and
// whether its app runs.
func (s *Share) derivedState(appRunning bool) (State, string) {
	switch {
	case s.containerState == "restarting":
		return StateError, "The connector keeps restarting; see its log with \"docker logs " + s.Connector + "\"."
	case s.containerState != "running":
		return StateError, "The connector isn't running (" + strings.ToLower(s.Detail) + ")."
	case s.Service == "":
		return StateLive, ""
	case !appRunning:
		return StateAppStopped, fmt.Sprintf("%s isn't running, so the link shows an error until it starts.", s.Service)
	case s.Mode == ModeQuick && len(s.URLs) == 0:
		return StateStarting, "Connecting to Cloudflare."
	}
	return StateLive, ""
}

// parseDockerTime reads "docker ps" creation times, such as
// "2026-12-19 10:04:05 +0000 UTC".
func parseDockerTime(text string) time.Time {
	parsed, err := time.Parse("2006-01-02 15:04:05 -0700 MST", text)
	if err != nil {
		return time.Time{}
	}
	return parsed.UTC()
}
