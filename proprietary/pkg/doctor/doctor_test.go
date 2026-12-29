// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package doctor

import (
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

func TestAnalyzeStoppedDocker(t *testing.T) {
	for _, detail := range []string{
		`template: :1:2: executing "" at <.ServerVersion>: reflect: indirection through nil pointer to embedded struct field Info`,
		"Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?",
	} {
		report := &Report{}
		analyze(report, Options{Server: "pi"}, parseFacts("os=Linux\narch=aarch64\ndocker=error "+detail+"\n"))
		for _, result := range report.Results {
			if result.Name == "Docker" && (result.Status != StatusError || !strings.Contains(result.Detail, "service isn't running")) {
				t.Errorf("%q: got %v %q", detail, result.Status, result.Detail)
			}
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
	checkLocalPorts(report, []uint16{busyPort, freePort}, map[uint16]string{busyPort: "map web to another port"})
	got := statuses(report)
	if got["Local port "+strconv.Itoa(int(busyPort))] != StatusError {
		t.Error("expected an error for the busy local port")
	}
	if fix := report.Results[0].Fix; !strings.HasSuffix(fix, ", or map web to another port.") {
		t.Errorf("fix = %q", fix)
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

// TestLocalPortFreeChecksIPv6 checks that a port taken only on [::1] isn't
// reported as free.
func TestLocalPortFreeChecksIPv6(t *testing.T) {
	listener, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip("IPv6 loopback isn't available")
	}
	defer listener.Close()
	port := uint16(listener.Addr().(*net.TCPAddr).Port)
	if LocalPortFree(port) {
		t.Errorf("port %d is taken on [::1] but reported free", port)
	}
}

func TestAnalyzeThisComputer(t *testing.T) {
	report := &Report{}
	analyze(report, Options{Server: "local", RemotePorts: []uint16{3000}},
		parseFacts("os=Darwin\narch=arm64\ndocker=error Cannot connect to the Docker daemon. Is the docker daemon running?\nlisten=127.0.0.1:3000\n"))
	names := map[string]Result{}
	for _, result := range report.Results {
		names[result.Name] = result
		if strings.Contains(result.Fix, "ssh") {
			t.Errorf("%s suggests ssh for this computer: %q", result.Name, result.Fix)
		}
	}
	if names["This computer"].Status != StatusOK {
		t.Errorf("this computer's connection check = %+v", names["This computer"])
	}
	if platform := names["Platform"]; platform.Status != StatusOK || platform.Detail != "macOS arm64." {
		t.Errorf("platform check = %+v", platform)
	}
	if docker := names["Docker"]; docker.Fix != "Start Docker Desktop." {
		t.Errorf("Docker fix = %q", docker.Fix)
	}
	if _, found := names["Server port 3000"]; found {
		t.Error("server ports are checked on this computer")
	}
}

func TestSupportsStartInterval(t *testing.T) {
	for version, want := range map[string]bool{
		"28.5.0": true, "25.0.0-rc.1": true, "24.0.7": false, "20.10.24+dfsg1": false, "": false, "dev": false,
	} {
		if got := supportsStartInterval(version); got != want {
			t.Errorf("supportsStartInterval(%q) = %v", version, got)
		}
	}
}
