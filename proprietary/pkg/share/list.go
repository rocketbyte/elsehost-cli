// Copyright (c) 2026 RocketByte. All rights reserved.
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

// Share is a running share, as its connector describes it.
type Share struct {
	// Name is the connector's name.
	Name string `json:"name"`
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
		`"tunnel":{{json (.Label "` + LabelTunnel + `")}}}`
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
}

// quickURLPattern matches quick links.
var quickURLPattern = regexp.MustCompile(`^https://[a-z0-9-]+\.trycloudflare\.com$`)

// metricsPortPattern finds the metrics server's host address in "docker ps"
// ports, such as "127.0.0.1:55012->20241/tcp".
var metricsPortPattern = regexp.MustCompile(`((?:127\.0\.0\.1|\[::1\]):\d+)->` + strconv.Itoa(metricsPort) + `/tcp`)

// ParseList reads ListScript's output. Shares are sorted by local port,
// then name. Quick links come from the connectors' logs; the caller fills in
// the URLs of domain shares (see Client.Hostnames).
func ParseList(output string) []*Share {
	running := make(map[string]bool)
	urls := make(map[string]string)
	var shares []*Share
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
			share := &Share{
				Name:           listed.Name,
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
	return shares
}

// derivedState works out a share's state from its connector's state and
// whether its app runs.
func (s *Share) derivedState(appRunning bool) (State, string) {
	switch {
	case s.containerState == "restarting":
		return StateError, "The connector keeps restarting; see its log with \"docker logs " + s.Name + "\"."
	case s.containerState != "running":
		return StateError, "The connector isn't running (" + strings.ToLower(s.Detail) + ")."
	case !appRunning:
		return StateAppStopped, fmt.Sprintf("%s isn't running, so the link shows an error until it starts.", s.Service)
	case s.Mode == ModeQuick && len(s.URLs) == 0:
		return StateStarting, "Connecting to Cloudflare."
	}
	return StateLive, ""
}

// SetHostnames sets a domain share's URLs from its tunnel's hostnames, and
// marks it as starting when they're unknown.
func (s *Share) SetHostnames(hostnames []string) {
	s.URLs = []string{}
	for _, hostname := range hostnames {
		s.URLs = append(s.URLs, "https://"+hostname)
	}
	if s.State == StateLive && len(s.URLs) == 0 {
		s.State, s.Detail = StateStarting, "Connecting to Cloudflare."
	}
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
