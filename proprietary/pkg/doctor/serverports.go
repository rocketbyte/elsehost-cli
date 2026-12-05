// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package doctor

import (
	"context"
	"strconv"
	"strings"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/remote"
)

// ServerPortUse is what listens on a server's TCP ports.
type ServerPortUse struct {
	// Listening are the ports that something listens on.
	Listening map[uint16]bool
	// Projects are the Docker Compose projects whose containers publish a
	// port, by port. Ports published by other containers, or by programs
	// outside Docker, aren't listed.
	Projects map[uint16]string
}

// serverPortUseScript lists the server's listening sockets ("L <address>")
// and the ports that Compose projects' containers publish ("D <project>
// <ports>"). Docker may be missing or unreachable for this user; then only
// the sockets are listed. It takes no input, so nothing is interpolated.
const serverPortUseScript = "{\n" + serverPortsScript + `} | sed 's/^/L /'
if command -v docker >/dev/null 2>&1; then
  docker ps --format '{{.Label "com.docker.compose.project"}}	{{.Ports}}' 2>/dev/null | sed 's/^/D /'
fi
`

// ServerPortsInUse returns what listens on the server's TCP ports, with the
// Compose projects that publish them, in one SSH round trip.
func ServerPortsInUse(ctx context.Context, server string) (*ServerPortUse, error) {
	ctx, cancel := context.WithTimeout(ctx, sshTimeout)
	defer cancel()
	result, err := remote.Run(ctx, server, serverPortUseScript)
	if err != nil {
		return nil, err
	}
	return parseServerPortUse(result.Output), nil
}

// parseServerPortUse reads serverPortUseScript's output.
func parseServerPortUse(output string) *ServerPortUse {
	use := &ServerPortUse{Listening: map[uint16]bool{}, Projects: map[uint16]string{}}
	for _, line := range strings.Split(output, "\n") {
		kind, rest, ok := strings.Cut(strings.TrimRight(line, "\r"), " ")
		if !ok {
			continue
		}
		switch kind {
		case "L":
			for port := range listeningPorts([]string{strings.TrimSpace(rest)}) {
				use.Listening[port] = true
			}
		case "D":
			project, ports, _ := strings.Cut(rest, "\t")
			if project = strings.TrimSpace(project); project == "" {
				continue
			}
			for _, port := range publishedPorts(ports) {
				use.Projects[port] = project
			}
		}
	}
	return use
}

// maxPublishedRange bounds the ports read from one published range, such as
// "0.0.0.0:3000-3005->3000-3005/tcp", so that odd output can't make a huge
// map.
const maxPublishedRange = 1024

// publishedPorts reads the host ports from docker ps's Ports column, such as
// "127.0.0.1:3000->3000/tcp, [::1]:3000->3000/tcp, 5432/tcp". Ports that
// aren't published on the host (no "->") are skipped.
func publishedPorts(column string) []uint16 {
	var ports []uint16
	for _, item := range strings.Split(column, ",") {
		host, _, published := strings.Cut(strings.TrimSpace(item), "->")
		if !published {
			continue
		}
		colon := strings.LastIndexByte(host, ':')
		if colon < 0 {
			continue
		}
		first, last, isRange := strings.Cut(host[colon+1:], "-")
		if !isRange {
			last = first
		}
		low, errLow := strconv.ParseUint(first, 10, 16)
		high, errHigh := strconv.ParseUint(last, 10, 16)
		if errLow != nil || errHigh != nil || low == 0 || high < low || high-low >= maxPublishedRange {
			continue
		}
		for port := low; port <= high; port++ {
			ports = append(ports, uint16(port))
		}
	}
	return ports
}
