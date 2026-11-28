// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package doctor checks that a server and the local machine are ready to run
// an Offload project: the server is reachable over SSH without prompts, Docker
// and Docker Compose work for the SSH user, image pulls won't fail because of
// a missing credential helper, there's enough disk space, and the ports that
// the project needs are free.
package doctor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/dustin/go-humanize"

	"github.com/rocketbyte/offload-runtime/pkg/ssh"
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
}

const (
	// sshTimeout bounds the whole remote check, including connection setup.
	sshTimeout = 45 * time.Second
	// warningFreeBytes is the free disk space below which a warning is shown.
	warningFreeBytes = 5 * 1000 * 1000 * 1000
	// errorFreeBytes is the free disk space below which the check fails.
	errorFreeBytes = 1 * 1000 * 1000 * 1000
)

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
	checkLocalPorts(report, options.LocalPorts)

	// Gather facts from the server.
	ctx, cancel := context.WithTimeout(ctx, sshTimeout)
	defer cancel()
	output, err := runRemoteScript(ctx, options.Server)
	if err != nil {
		name := "SSH connection to " + options.Server
		detail, fix := explainSSHError(options.Server, err)
		report.add(name, StatusError, detail, fix)
		return report
	}
	analyze(report, options, parseFacts(output))
	return report
}

// sshError carries the standard error output of a failed SSH invocation.
type sshError struct {
	err    error
	stderr string
}

// Error implements error.
func (e *sshError) Error() string {
	if e.stderr != "" {
		return e.stderr
	}
	return e.err.Error()
}

// runRemoteScript runs remoteScript on the server and returns its output.
// BatchMode makes SSH fail instead of prompting, which is exactly the
// condition that Offload's own SSH transport needs to work unattended.
func runRemoteScript(ctx context.Context, server string) (string, error) {
	command, err := ssh.SSHCommand(ctx,
		"-o", "BatchMode=yes",
		ssh.ConnectTimeoutFlag(20),
		server,
		"sh", "-s",
	)
	if err != nil {
		return "", err
	}
	var stdout, stderr bytes.Buffer
	command.Stdin = strings.NewReader(remoteScript)
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", &sshError{err: err, stderr: "timed out connecting to the server"}
		}
		return "", &sshError{err: err, stderr: lastLine(stderr.String())}
	}
	return stdout.String(), nil
}

// explainSSHError turns an SSH failure into a description and a fix.
func explainSSHError(server string, err error) (string, string) {
	message := err.Error()
	var execErr *exec.Error
	if errors.As(err, &execErr) || strings.Contains(message, "unable to identify 'ssh' command") {
		return "The ssh command isn't installed on this computer.", "Install an OpenSSH client."
	}
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "host key verification failed"):
		return "The server's host key isn't trusted yet.",
			fmt.Sprintf("Run \"ssh %s\" once, check the fingerprint, and answer yes.", server)
	case strings.Contains(lower, "permission denied"):
		return "The server rejected the login. Offload needs key-based login without a password prompt.",
			fmt.Sprintf("Run \"ssh-copy-id %s\", or set IdentityFile for it in ~/.ssh/config.", server)
	case strings.Contains(lower, "could not resolve hostname"):
		return "The server name couldn't be resolved.",
			fmt.Sprintf("Add a \"Host %s\" entry with its HostName to ~/.ssh/config, or use its IP address.", server)
	case strings.Contains(lower, "timed out"), strings.Contains(lower, "connection refused"),
		strings.Contains(lower, "no route to host"), strings.Contains(lower, "network is unreachable"):
		return "The server couldn't be reached: " + message,
			"Check that the server is on and running an SSH server, and that this computer can reach it."
	default:
		return "SSH failed: " + message, fmt.Sprintf("Check that \"ssh %s true\" works without prompts.", server)
	}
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
	report.add("SSH connection to "+server, StatusOK, "Connected without prompts.", "")

	// Platform. The agent bundle covers the common server platforms.
	operatingSystem, architecture := first(facts, "os"), first(facts, "arch")
	switch {
	case operatingSystem == "Linux" && isCommonArchitecture(architecture):
		report.add("Server platform", StatusOK, "Linux "+architecture+".", "")
	case operatingSystem == "":
		report.add("Server platform", StatusWarning,
			"Couldn't detect the server's operating system. Offload is tested with Linux servers.", "")
	default:
		report.add("Server platform", StatusWarning,
			fmt.Sprintf("%s %s isn't a tested server platform. Offload is tested with Linux on x86_64 and arm64.",
				operatingSystem, architecture), "")
	}

	// Docker.
	dockerState, dockerDetail, _ := strings.Cut(first(facts, "docker"), " ")
	switch dockerState {
	case "ok":
		report.add("Docker", StatusOK, "Docker Engine "+dockerDetail+", usable without sudo.", "")
	case "missing":
		report.add("Docker", StatusError, "Docker isn't installed on the server.",
			"Install Docker Engine: https://docs.docker.com/engine/install/")
	default:
		if strings.Contains(strings.ToLower(dockerDetail), "permission denied") {
			report.add("Docker", StatusError,
				"Your server user can't use Docker without sudo.",
				fmt.Sprintf("Run: ssh -t %s 'sudo usermod -aG docker $USER' (takes effect on the next login).", server))
		} else {
			report.add("Docker", StatusError, "Docker isn't working: "+dockerDetail,
				fmt.Sprintf("Run: ssh -t %s 'sudo systemctl enable --now docker'", server))
		}
	}

	// Docker Compose. Only meaningful if Docker itself was found.
	if dockerState != "missing" {
		composeState, composeVersion, _ := strings.Cut(first(facts, "compose"), " ")
		if composeState == "ok" {
			report.add("Docker Compose", StatusOK, "Version "+composeVersion+".", "")
		} else {
			report.add("Docker Compose", StatusError, "The docker compose plugin isn't installed on the server.",
				"Install it: https://docs.docker.com/compose/install/linux/")
		}
	}

	// Credential helper. A leftover Docker Desktop configuration makes every
	// image pull fail.
	if credentials := first(facts, "credstore"); credentials != "" {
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
			report.add("Disk space", StatusError, detail, "Free up space on the server; images and builds need several GB.")
		case free < warningFreeBytes:
			report.add("Disk space", StatusWarning, detail, "Consider freeing space; images and builds can use several GB.")
		default:
			report.add("Disk space", StatusOK, detail, "")
		}
	}

	// Ports on the server.
	listening := listeningPorts(facts["listen"])
	for _, port := range options.RemotePorts {
		if listening[port] {
			report.add(fmt.Sprintf("Server port %d", port), StatusWarning,
				"Something on the server is already listening on this port. If it's this project from an earlier run, "+
					"that's fine; otherwise the container that publishes it won't start.",
				fmt.Sprintf("Check with: ssh %s 'docker ps; ss -ltnp | grep :%d'", server, port))
		}
	}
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
func checkLocalPorts(report *Report, ports []uint16) {
	for _, port := range ports {
		name := fmt.Sprintf("Local port %d", port)
		listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))))
		if err != nil {
			report.add(name, StatusError, "Another program on this computer is already using this port.",
				fmt.Sprintf("Stop that program (find it with: %s) or change this forward's source port in offload.yml.",
					portOwnerCommand(port)))
			continue
		}
		listener.Close()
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

// lastLine returns the last non-empty line of text.
func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
