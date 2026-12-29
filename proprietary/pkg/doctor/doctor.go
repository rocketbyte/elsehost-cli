// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package doctor checks that a server and the local machine are ready to run
// an Offload project: the server is reachable over SSH without prompts, Docker
// and Docker Compose work for the SSH user, image pulls won't fail because of
// a missing credential helper, there's enough disk space, and the ports that
// the project needs are free.
package doctor

import (
	"context"
	"fmt"
	"net"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/dustin/go-humanize"

	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/remote"
)

// Status is the outcome of a single check.
type Status uint8

const (
	// StatusOK indicates that the check passed.
	StatusOK Status = iota
	// StatusWarning indicates something worth fixing that won't stop the
	// project from starting.
	StatusWarning
	// StatusError indicates a problem that will stop the project from working.
	StatusError
)

// Result is the outcome of a single check.
type Result struct {
	// Name is a short description of what was checked.
	Name string
	// Status is the outcome.
	Status Status
	// Detail explains the outcome.
	Detail string
	// Fix is a suggested command or action, if the check didn't pass.
	Fix string
}

// Report is the outcome of all checks.
type Report struct {
	// Results are the individual check results, in the order they ran.
	Results []Result
	// StartInterval indicates that the server's Docker can check a service
	// often only until it's ready (see stack.Options).
	StartInterval bool
}

// HasErrors indicates whether or not any check failed.
func (r *Report) HasErrors() bool {
	for _, result := range r.Results {
		if result.Status == StatusError {
			return true
		}
	}
	return false
}

// add appends a result.
func (r *Report) add(name string, status Status, detail, fix string) {
	r.Results = append(r.Results, Result{Name: name, Status: status, Detail: detail, Fix: fix})
}

// Options configure the checks.
type Options struct {
	// Server is the SSH destination to check.
	Server string
	// LocalPorts are ports that must be free on this machine so that port
	// forwards can listen on them.
	LocalPorts []uint16
	// RemotePorts are ports that the project publishes on the server.
	RemotePorts []uint16
	// PortFixes are fixes to suggest for ports that are in use, by port,
	// replacing the generic advice.
	PortFixes map[uint16]string
}

const (
	// sshTimeout bounds the whole remote check, including connection setup.
	sshTimeout = 45 * time.Second
	// warningFreeBytes is the free disk space below which a warning is shown.
	warningFreeBytes = 5 * 1000 * 1000 * 1000
	// errorFreeBytes is the free disk space below which the check fails.
	errorFreeBytes = 1 * 1000 * 1000 * 1000
)

// supportsStartInterval indicates whether a Docker Engine version has health
// checks with a start interval, which came with version 25.
func supportsStartInterval(version string) bool {
	major, _, _ := strings.Cut(version, ".")
	number, err := strconv.Atoi(major)
	return err == nil && number >= 25
}

// remoteScript gathers facts about the server in a single SSH round trip. It
// prints one key=value fact per line and must stay POSIX sh compatible. The C
// locale keeps tool output (such as decimal separators) predictable.
const remoteScript = `export LC_ALL=C
echo "os=$(uname -s 2>/dev/null)"
echo "arch=$(uname -m 2>/dev/null)"
if command -v docker >/dev/null 2>&1; then
  if out=$(docker info --format '{{.ServerVersion}}' 2>&1); then
    echo "docker=ok $out"
  else
    echo "docker=error $(printf '%s' "$out" | tr '\n' ' ' | cut -c1-300)"
  fi
  if out=$(docker compose version --short 2>/dev/null); then
    echo "compose=ok $out"
  else
    echo "compose=missing"
  fi
else
  echo "docker=missing"
fi
cfg="${DOCKER_CONFIG:-$HOME/.docker}/config.json"
if [ -f "$cfg" ]; then
  store=$(sed -n 's/.*"credsStore"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$cfg" | head -n 1)
  if [ -n "$store" ]; then
    if command -v "docker-credential-$store" >/dev/null 2>&1; then
      echo "credstore=ok $store"
    else
      echo "credstore=missing $store"
    fi
  fi
fi
echo "diskfree_kb=$(df -Pk "$HOME" 2>/dev/null | awk 'NR==2 {print $4}')"
if command -v ss >/dev/null 2>&1; then
  ss -ltn 2>/dev/null | awk 'NR>1 {print "listen=" $4}'
elif command -v netstat >/dev/null 2>&1; then
  netstat -ltn 2>/dev/null | awk 'NR>2 {print "listen=" $4}'
fi
`

// Run performs all checks.
func Run(ctx context.Context, options Options) *Report {
	report := &Report{}

	// Check local ports first since they don't need the network.
	checkLocalPorts(report, options.LocalPorts, options.PortFixes)

	// Gather facts from the server.
	ctx, cancel := context.WithTimeout(ctx, sshTimeout)
	defer cancel()
	result, err := remote.Run(ctx, options.Server, remoteScript)
	if err != nil {
		name := connectionCheck(options.Server)
		detail, fix := remote.Explain(options.Server, err)
		report.add(name, StatusError, detail, fix)
		return report
	}
	analyze(report, options, parseFacts(result.Output))
	return report
}

// connectionCheck names the check that reaches the server.
func connectionCheck(server string) string {
	if remote.IsLocal(server) {
		return "This computer"
	}
	return "SSH connection to " + server
}

// onServer returns how to run a command on the server, for fixes: in a
// terminal on this computer, or over SSH.
func onServer(server, command string) string {
	if remote.IsLocal(server) {
		return "Run: " + command
	}
	return fmt.Sprintf("Run: ssh -t %s '%s'", server, command)
}

// parseFacts parses the key=value output of remoteScript. Keys that appear
// more than once (such as listen) accumulate values.
func parseFacts(output string) map[string][]string {
	facts := make(map[string][]string)
	for _, line := range strings.Split(output, "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), "=")
		if found {
			facts[key] = append(facts[key], strings.TrimSpace(value))
		}
	}
	return facts
}

// first returns the first value for a fact, or an empty string.
func first(facts map[string][]string, key string) string {
	if values := facts[key]; len(values) > 0 {
		return values[0]
	}
	return ""
}

// analyze turns server facts into check results.
func analyze(report *Report, options Options, facts map[string][]string) {
	server := options.Server
	local := remote.IsLocal(server)
	if local {
		report.add(connectionCheck(server), StatusOK, "Projects run with Docker on this computer, without SSH.", "")
	} else {
		report.add(connectionCheck(server), StatusOK, "Connected without prompts.", "")
	}

	// Platform. The agent bundle covers the common server platforms; this
	// computer runs projects with Docker on macOS too.
	operatingSystem, architecture := first(facts, "os"), first(facts, "arch")
	switch {
	case local && (operatingSystem == "Darwin" || operatingSystem == "Linux"):
		name := map[string]string{"Darwin": "macOS", "Linux": "Linux"}[operatingSystem]
		report.add("Platform", StatusOK, name+" "+architecture+".", "")
	case operatingSystem == "Linux" && isCommonArchitecture(architecture):
		report.add("Server platform", StatusOK, "Linux "+architecture+".", "")
	case operatingSystem == "":
		report.add("Server platform", StatusWarning,
			"Couldn't detect the server's operating system. Elsehost is tested with Linux servers.", "")
	default:
		report.add("Server platform", StatusWarning,
			fmt.Sprintf("%s %s isn't a tested server platform. Elsehost is tested with Linux on x86_64 and arm64.",
				operatingSystem, architecture), "")
	}

	// Docker.
	dockerState, dockerDetail, _ := strings.Cut(first(facts, "docker"), " ")
	switch dockerState {
	case "ok":
		report.add("Docker", StatusOK, "Docker Engine "+dockerDetail+", usable without sudo.", "")
		report.StartInterval = supportsStartInterval(dockerDetail)
	case "missing":
		if local {
			report.add("Docker", StatusError, "Docker isn't installed on this computer.",
				"Install Docker Desktop (https://docs.docker.com/desktop/) or Docker Engine (https://docs.docker.com/engine/install/).")
		} else {
			report.add("Docker", StatusError, "Docker isn't installed on the server.",
				"Install Docker Engine: https://docs.docker.com/engine/install/")
		}
	default:
		// Docker Desktop is started as an app; Docker Engine as a service.
		startDocker := onServer(server, "sudo systemctl enable --now docker")
		if local && operatingSystem == "Darwin" {
			startDocker = "Start Docker Desktop."
		}
		if strings.Contains(strings.ToLower(dockerDetail), "permission denied") {
			who := "Your server user"
			if local {
				who = "Your user"
			}
			report.add("Docker", StatusError,
				who+" can't use Docker without sudo.",
				onServer(server, "sudo usermod -aG docker $USER")+" (takes effect on the next login).")
		} else if daemonUnreachable(dockerDetail) {
			// Depending on the version, the CLI reports an unreachable daemon
			// as a connection error or as a template error on missing data.
			detail := "Docker is installed, but its service isn't running."
			if local {
				detail = "Docker is installed, but it isn't running."
			}
			report.add("Docker", StatusError, detail, startDocker)
		} else {
			report.add("Docker", StatusError, "Docker isn't working: "+dockerDetail, startDocker)
		}
	}

	// Docker Compose. Only meaningful if Docker itself was found.
	if dockerState != "missing" {
		composeState, composeVersion, _ := strings.Cut(first(facts, "compose"), " ")
		if composeState == "ok" {
			report.add("Docker Compose", StatusOK, "Version "+composeVersion+".", "")
		} else {
			where := "the server"
			if local {
				where = "this computer"
			}
			report.add("Docker Compose", StatusError, "The docker compose plugin isn't installed on "+where+".",
				"Install it: https://docs.docker.com/compose/install/")
		}
	}

	// Credential helper. A leftover Docker Desktop configuration makes every
	// image pull fail.
	if credentials := first(facts, "credstore"); credentials != "" && !local {
		state, helper, _ := strings.Cut(credentials, " ")
		if state == "missing" {
			report.add("Docker credentials", StatusError,
				fmt.Sprintf("Docker is configured to use the %q credential helper, which isn't installed, so image pulls will fail. "+
					"This is usually left over from Docker Desktop.", helper),
				fmt.Sprintf("Remove the \"credsStore\" line from ~/.docker/config.json on the server (back it up first): "+
					"ssh %s 'cp ~/.docker/config.json ~/.docker/config.json.bak && sed -i \"/credsStore/d\" ~/.docker/config.json'",
					server))
		}
	}

	// Disk space.
	if freeKB, err := strconv.ParseUint(first(facts, "diskfree_kb"), 10, 64); err == nil {
		free := freeKB * 1024
		detail := humanize.Bytes(free) + " free in your home directory."
		switch {
		case free < errorFreeBytes:
			report.add("Disk space", StatusError, detail, "Free up space; images and builds need several GB.")
		case free < warningFreeBytes:
			report.add("Disk space", StatusWarning, detail, "Consider freeing space; images and builds can use several GB.")
		default:
			report.add("Disk space", StatusOK, detail, "")
		}
	}

	// Ports on the server. On this computer, they're the local ports, which
	// are checked as such.
	if local {
		return
	}
	listening := listeningPorts(facts["listen"])
	for _, port := range options.RemotePorts {
		if listening[port] {
			fix := fmt.Sprintf("Check with: ssh %s 'docker ps; ss -ltnp | grep :%d'", server, port)
			if options.PortFixes[port] != "" {
				fix += "; if it's another project, " + options.PortFixes[port]
			}
			report.add(fmt.Sprintf("Server port %d", port), StatusWarning,
				"Something on the server is already listening on this port. If it's this project from an earlier run, "+
					"that's fine; otherwise the container that publishes it won't start.", fix)
		}
	}
}

// daemonUnreachable indicates whether Docker CLI output means that the Docker
// daemon couldn't be reached.
func daemonUnreachable(output string) bool {
	output = strings.ToLower(output)
	for _, hint := range []string{"cannot connect to the docker daemon", "is the docker daemon running", "nil pointer", "docker.sock: connect"} {
		if strings.Contains(output, hint) {
			return true
		}
	}
	return false
}

// isCommonArchitecture indicates whether or not uname -m reports an
// architecture included in standard agent bundles.
func isCommonArchitecture(architecture string) bool {
	switch architecture {
	case "x86_64", "amd64", "aarch64", "arm64":
		return true
	default:
		return false
	}
}

// serverPortsScript lists the TCP ports the server listens on.
const serverPortsScript = `if command -v ss >/dev/null 2>&1; then
  ss -ltn 2>/dev/null | awk 'NR>1 {print $4}'
elif command -v netstat >/dev/null 2>&1; then
  netstat -ltn 2>/dev/null | awk 'NR>2 {print $4}'
fi
`

// ServerPorts returns the TCP ports that something listens on on the server.
func ServerPorts(ctx context.Context, server string) (map[uint16]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, sshTimeout)
	defer cancel()
	result, err := remote.Run(ctx, server, serverPortsScript)
	if err != nil {
		return nil, err
	}
	return listeningPorts(strings.Fields(result.Output)), nil
}

// LocalPortFree indicates whether a port can be listened on locally. Both
// loopback addresses are checked: a browser may connect to "localhost"
// through either, so a program listening on just [::1] (as many dev servers
// do) would answer instead of the forwarded service.
func LocalPortFree(port uint16) bool {
	if !canListen("127.0.0.1", port) {
		return false
	}
	// A computer without IPv6 has nothing listening on [::1].
	return canListen("::1", port) || !canListen("::1", 0)
}

// canListen indicates whether a port can be listened on at an address.
func canListen(address string, port uint16) bool {
	listener, err := net.Listen("tcp", net.JoinHostPort(address, strconv.Itoa(int(port))))
	if err != nil {
		return false
	}
	listener.Close()
	return true
}

// listeningPorts extracts port numbers from listening socket addresses such
// as 0.0.0.0:22, [::]:22, *:22, or 127.0.0.1:3000.
func listeningPorts(addresses []string) map[uint16]bool {
	ports := make(map[uint16]bool)
	for _, address := range addresses {
		colon := strings.LastIndexByte(address, ':')
		if colon < 0 {
			continue
		}
		if port, err := strconv.ParseUint(address[colon+1:], 10, 16); err == nil {
			ports[uint16(port)] = true
		}
	}
	return ports
}

// checkLocalPorts verifies that each port can be listened on locally, which is
// what the port forwards will need to do.
func checkLocalPorts(report *Report, ports []uint16, fixes map[uint16]string) {
	for _, port := range ports {
		name := fmt.Sprintf("Local port %d", port)
		if !LocalPortFree(port) {
			fix := fixes[port]
			if fix == "" {
				fix = "change this forward's source port in elsehost.yaml"
			}
			report.add(name, StatusError, "Another program on this computer is already using this port. "+
				"It may be another project, or a project started by a different copy of Elsehost.",
				fmt.Sprintf("Stop that program (find it with: %s), or %s.", portOwnerCommand(port), fix))
			continue
		}
		report.add(name, StatusOK, "Free.", "")
	}
}

// portOwnerCommand returns a command that shows which process uses a port.
func portOwnerCommand(port uint16) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("netstat -ano | findstr :%d", port)
	}
	return fmt.Sprintf("lsof -iTCP:%d -sTCP:LISTEN", port)
}
