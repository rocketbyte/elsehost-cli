// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package listen finds the TCP ports that a project's services listen on in
// their containers on a server.
//
// It reads each container's socket table from the server's /proc, through the
// container's process ID, so it works with any image (including ones without
// a shell or networking tools) and doesn't need root: a container's network
// namespace tables are readable by any user.
package listen

import (
	"bufio"
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/remote"
)

// Listener is a port that a service listens on.
type Listener struct {
	// Port is the port in the service's container.
	Port uint16
	// Loopback indicates that the service listens on it only on its
	// container's loopback interface, where nothing outside the container
	// can reach it.
	Loopback bool
}

var (
	// serviceNamePattern matches Compose service names that are safe to put
	// in a shell command.
	serviceNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	// pathPattern matches directories and files that are safe to put in a
	// shell command, including a leading "~/" for the home directory.
	pathPattern = regexp.MustCompile(`^(~/)?[A-Za-z0-9._/-]+$`)
)

// serviceMarker starts each service's output in the probe script.
const serviceMarker = "offload-service "

// Script returns the shell script that prints the socket tables of the
// services' containers. directory is the project folder on the server, and
// composeFile is relative to it.
func Script(directory, composeFile string, services []string) (string, error) {
	if !pathPattern.MatchString(directory) || !pathPattern.MatchString(composeFile) || strings.HasPrefix(composeFile, "-") {
		return "", fmt.Errorf("unsupported project path %q or Compose file %q", directory, composeFile)
	}
	var script strings.Builder
	fmt.Fprintf(&script, "cd %s || exit 1\n", directory)
	for _, service := range services {
		if !serviceNamePattern.MatchString(service) {
			return "", fmt.Errorf("unsupported service name %q", service)
		}
		// An empty or zero process ID would read the server's own tables
		// (/proc//net or /proc/0), so containers that aren't running are
		// skipped. Where containers run in a virtual machine (Docker Desktop
		// on this computer), their processes aren't in the host's /proc, so
		// the table is read inside the container.
		fmt.Fprintf(&script, `for c in $(docker compose -f %s ps -q %s 2>/dev/null); do
  pid=$(docker inspect -f '{{.State.Pid}}' "$c" 2>/dev/null)
  case "$pid" in ''|0|*[!0-9]*) continue ;; esac
  echo '%s%s'
  if [ -r "/proc/$pid/net/tcp" ]; then
    cat "/proc/$pid/net/tcp" "/proc/$pid/net/tcp6" 2>/dev/null
  else
    docker exec "$c" cat /proc/net/tcp /proc/net/tcp6 2>/dev/null
  fi
done
`, composeFile, service, serviceMarker, service)
	}
	// A container whose tables can't be read has no listeners.
	script.WriteString("true\n")
	return script.String(), nil
}

// Parse reads the probe script's output into each service's listeners,
// sorted by port.
func Parse(output string) map[string][]Listener {
	ports := make(map[string]map[uint16]bool) // port -> loopback only
	service := ""
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if name, ok := strings.CutPrefix(line, serviceMarker); ok {
			service = name
			if ports[service] == nil {
				ports[service] = make(map[uint16]bool)
			}
			continue
		}
		fields := strings.Fields(line)
		// Socket table rows are "sl local_address rem_address st ...", and
		// state 0A is LISTEN.
		if service == "" || len(fields) < 4 || fields[3] != "0A" {
			continue
		}
		address, portHex, ok := strings.Cut(fields[1], ":")
		if !ok {
			continue
		}
		port, err := strconv.ParseUint(portHex, 16, 16)
		if err != nil || port == 0 {
			continue
		}
		loopback := isLoopback(address)
		if previous, seen := ports[service][uint16(port)]; seen {
			loopback = loopback && previous
		}
		ports[service][uint16(port)] = loopback
	}

	result := make(map[string][]Listener, len(ports))
	for service, byPort := range ports {
		listeners := make([]Listener, 0, len(byPort))
		for port, loopback := range byPort {
			listeners = append(listeners, Listener{Port: port, Loopback: loopback})
		}
		sort.Slice(listeners, func(i, j int) bool { return listeners[i].Port < listeners[j].Port })
		result[service] = listeners
	}
	return result
}

// isLoopback reports whether a socket table address (hexadecimal, in the
// kernel's byte order) is a loopback address: 127.0.0.0/8, ::1, or an
// IPv4-mapped 127.0.0.0/8 address.
func isLoopback(address string) bool {
	address = strings.ToUpper(address)
	switch len(address) {
	case 8:
		// The first octet is the last byte in the little-endian form.
		return strings.HasSuffix(address, "7F")
	case 32:
		if address == "00000000000000000000000001000000" {
			return true
		}
		return strings.HasPrefix(address, "0000000000000000FFFF0000") && strings.HasSuffix(address, "7F")
	}
	return false
}

// Probe returns the listeners of the services' containers on the server.
// Services whose containers aren't running are missing from the result.
func Probe(ctx context.Context, server, directory, composeFile string, services []string) (map[string][]Listener, error) {
	script, err := Script(directory, composeFile, services)
	if err != nil {
		return nil, err
	}
	result, err := remote.Run(ctx, server, script)
	if err != nil {
		return nil, err
	}
	return Parse(result.Output), nil
}
