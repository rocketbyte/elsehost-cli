// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package doctor

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"testing"
)

// statuses maps check names to their statuses.
func statuses(report *Report) map[string]Status {
	result := make(map[string]Status)
	for _, r := range report.Results {
		result[r.Name] = r.Status
	}
	return result
}

func TestAnalyzeHealthyServer(t *testing.T) {
	output := `os=Linux
arch=x86_64
docker=ok 28.5.0
compose=ok 2.39.4
diskfree_kb=55000000
listen=0.0.0.0:22
listen=[::]:22
listen=127.0.0.1:3000
`
	report := &Report{}
	analyze(report, Options{Server: "homelab", RemotePorts: []uint16{3000, 8080}}, parseFacts(output))

	if report.HasErrors() {
		t.Fatalf("unexpected errors: %+v", report.Results)
	}
	got := statuses(report)
	for _, name := range []string{"SSH connection to homelab", "Server platform", "Docker", "Docker Compose", "Disk space"} {
		if status, ok := got[name]; !ok || status != StatusOK {
			t.Errorf("check %q: got status %v (present: %v), expected OK", name, status, ok)
		}
	}
	if got["Server port 3000"] != StatusWarning {
		t.Error("expected a warning for the busy server port 3000")
	}
	if _, ok := got["Server port 8080"]; ok {
		t.Error("unexpected result for the free server port 8080")
	}
}

func TestAnalyzeBrokenServer(t *testing.T) {
	// This is the state that homelab was in before it was fixed by hand.
	output := `os=Linux
arch=aarch64
docker=error permission denied while trying to connect to the Docker daemon socket at unix:///var/run/docker.sock
compose=ok 2.39.4
credstore=missing desktop
diskfree_kb=600000
`
	report := &Report{}
	analyze(report, Options{Server: "homelab"}, parseFacts(output))

	got := statuses(report)
	for _, name := range []string{"Docker", "Docker credentials", "Disk space"} {
		if got[name] != StatusError {
			t.Errorf("check %q: got status %v, expected error", name, got[name])
		}
	}
	for _, result := range report.Results {
		if result.Name == "Docker" && !strings.Contains(result.Fix, "usermod -aG docker") {
			t.Errorf("Docker fix doesn't mention the docker group: %q", result.Fix)
		}
	}
}

func TestAnalyzeMissingDocker(t *testing.T) {
	report := &Report{}
	analyze(report, Options{Server: "vps"}, parseFacts("os=Linux\narch=x86_64\ndocker=missing\n"))
	got := statuses(report)
	if got["Docker"] != StatusError {
		t.Error("expected an error for missing Docker")
	}
	if _, ok := got["Docker Compose"]; ok {
		t.Error("Compose shouldn't be checked when Docker is missing")
	}
}

func TestExplainSSHError(t *testing.T) {
	tests := map[string]string{
		"Host key verification failed.":                             "fingerprint",
		"user@vps: Permission denied (publickey).":                  "ssh-copy-id",
		"ssh: Could not resolve hostname nope: not known":           "~/.ssh/config",
		"ssh: connect to host 10.0.0.9 port 22: Connection refused": "SSH server",
	}
	for message, fixFragment := range tests {
		_, fix := explainSSHError("vps", &sshError{err: errors.New("exit status 255"), stderr: message})
		if !strings.Contains(fix, fixFragment) {
			t.Errorf("for %q: fix %q doesn't mention %q", message, fix, fixFragment)
		}
	}
}

func TestCheckLocalPorts(t *testing.T) {
	// Occupy a port, then find a second one that's free.
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	busyPort := uint16(busy.Addr().(*net.TCPAddr).Port)

	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	freePort := uint16(free.Addr().(*net.TCPAddr).Port)
	free.Close()

	report := &Report{}
	checkLocalPorts(report, []uint16{busyPort, freePort})
	got := statuses(report)
	if got["Local port "+strconv.Itoa(int(busyPort))] != StatusError {
		t.Error("expected an error for the busy local port")
	}
	if got["Local port "+strconv.Itoa(int(freePort))] != StatusOK {
		t.Error("expected the free local port to pass")
	}
}

func TestListeningPorts(t *testing.T) {
	ports := listeningPorts([]string{"0.0.0.0:22", "[::]:443", "*:80", "127.0.0.53%lo:53", "garbage"})
	for _, port := range []uint16{22, 443, 80, 53} {
		if !ports[port] {
			t.Errorf("port %d not detected", port)
		}
	}
	if len(ports) != 4 {
		t.Errorf("unexpected ports: %v", ports)
	}
}
