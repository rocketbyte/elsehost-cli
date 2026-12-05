// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/doctor"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/stack"
)

// sandboxManifest has a sandbox whose processes list their own ports, and a
// service with a mapped port. The ports are high, so they're unlikely to be
// taken on the computer that runs the tests.
const sandboxManifest = `version: 1
services:
  dev:
    image: node:22
    processes:
      web:
        command: pnpm dev
        ports: ["43000"]
      api:
        command: pnpm api
        ports: ["43001"]
  db:
    image: postgres:17
    ports: ["45432:5432"]
`

func parseManifest(t *testing.T, content string) *manifest.Manifest {
	t.Helper()
	m, err := manifest.Parse([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestLocalPortsSaveAndLoad(t *testing.T) {
	folder := newProject(t, map[string]string{manifest.FileName: sandboxManifest})
	if err := (localPorts{43000: 43010}).save(folder); err != nil {
		t.Fatal(err)
	}
	// It's ignored by git, like the rest of .offload.
	if _, err := os.Stat(folder.path(stack.Gitignore)); err != nil {
		t.Errorf("no .gitignore: %v", err)
	}
	loaded, err := loadLocalPorts(folder)
	if err != nil || !reflect.DeepEqual(loaded, localPorts{43000: 43010}) {
		t.Errorf("loaded %v, %v", loaded, err)
	}
	// Invalid entries are skipped: not a port, privileged, or to itself.
	content := `{"ports": {"x": 5000, "0": 5000, "43001": 80, "43002": 43002, "43003": 43004}}`
	if err := os.WriteFile(folder.path(stack.LocalPortsFile), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if loaded, _ := loadLocalPorts(folder); !reflect.DeepEqual(loaded, localPorts{43003: 43004}) {
		t.Errorf("loaded %v", loaded)
	}
	// Saving none removes the file.
	if err := (localPorts{}).save(folder); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(folder.path(stack.LocalPortsFile)); !os.IsNotExist(err) {
		t.Errorf("file still there: %v", err)
	}
	// A broken file is an error, so it can be reported.
	os.WriteFile(folder.path(stack.LocalPortsFile), []byte("{"), 0o644)
	if _, err := loadLocalPorts(folder); err == nil {
		t.Error("no error for a broken file")
	}
}

func TestLocalPortsForManifestAndApply(t *testing.T) {
	m := parseManifest(t, sandboxManifest)
	kept, notes := localPorts{
		43000: 43010, // applies
		49999: 49998, // offload.yml doesn't declare it anymore
		45432: 43001, // now another of the project's ports
	}.forManifest(m)
	if !reflect.DeepEqual(kept, localPorts{43000: 43010}) {
		t.Errorf("kept %v", kept)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "Port 45432 opens at 45432 again") {
		t.Errorf("notes %q", notes)
	}

	moved := localPorts{43000: 43010, 45432: 45433}.apply(m)
	if got := moved.Services.Get("dev").Processes[0].Ports; !reflect.DeepEqual(got, []string{"43010:43000"}) {
		t.Errorf("web ports %v", got)
	}
	if got := moved.Services.Get("db").Ports; !reflect.DeepEqual(got, []string{"45433:5432"}) {
		t.Errorf("db ports %v", got)
	}
	// The manifest itself isn't changed.
	if got := m.Services.Get("dev").Processes[0].Ports; !reflect.DeepEqual(got, []string{"43000"}) {
		t.Errorf("original changed: %v", got)
	}
	if service, process, container := portOwner(m, 43001); service != "dev" || process != "api" || container != 43001 {
		t.Errorf("owner %s %s %d", service, process, container)
	}
}

// TestPrepareWithMovedPorts checks that moved ports open at their new
// numbers, and are described with the ones offload.yml declares.
func TestPrepareWithMovedPorts(t *testing.T) {
	folder := newProject(t, map[string]string{manifest.FileName: sandboxManifest})
	if err := (localPorts{43000: 43010}).save(folder); err != nil {
		t.Fatal(err)
	}
	p, err := prepare(folder, parseManifest(t, sandboxManifest), "homelab", stack.Selection{})
	if err != nil {
		t.Fatal(err)
	}
	var locals []uint16
	for _, forward := range p.plan.Forwards {
		locals = append(locals, forward.LocalPort)
	}
	if !reflect.DeepEqual(locals, []uint16{43001, 43010, 45432}) {
		t.Errorf("forwards %v", locals)
	}
	if compose := string(p.files.Compose); !strings.Contains(compose, "43010:43000") {
		t.Errorf("compose file lacks the moved port:\n%s", compose)
	}
	described := toJSONManifest(folder.file, true, p.manifest, nil, p.moved)
	web := described.Services[0].Processes[0].Ports[0]
	if web != (jsonPort{Local: 43010, Container: 43000, Declared: 43000}) {
		t.Errorf("web port %+v", web)
	}
	if fix := p.portFixes()[43010]; !strings.Contains(fix, "offload ports move 43010") {
		t.Errorf("fix %q", fix)
	}
}

func TestCheckPorts(t *testing.T) {
	_, p := preparedProject(t, map[string]string{manifest.FileName: sandboxManifest})
	busyHere := map[uint16]bool{43000: true, 43002: true}
	probes := portProbes{
		localFree: func(port uint16) bool { return !busyHere[port] },
		server: &doctor.ServerPortUse{
			Listening: map[uint16]bool{43001: true, 45432: true, 43003: true},
			// 45432 is this project's own container from an earlier run,
			// which is replaced when it starts.
			Projects: map[uint16]string{43001: "blog", 45432: "My-Shop"},
		},
	}
	conflicts := checkPorts(p, nil, probes)
	want := []portConflict{
		// 43002 is busy here and 43003 on the server; 43001 is the
		// project's own.
		{Service: "dev", Process: "web", Port: 43000, Declared: 43000, Container: 43000, Local: true, Suggested: 43004},
		// The next free port that isn't already suggested.
		{Service: "dev", Process: "api", Port: 43001, Declared: 43001, Container: 43001, Server: true, ServerProject: "blog", Suggested: 43005},
	}
	if !reflect.DeepEqual(conflicts, want) {
		t.Errorf("conflicts\n%+v\nwant\n%+v", conflicts, want)
	}
	if text := describeConflict(conflicts[1], "homelab"); text != `in use by the project "blog" on homelab` {
		t.Errorf("described as %q", text)
	}

	// Without the server, only this computer's ports count.
	if conflicts := checkPorts(p, nil, portProbes{localFree: probes.localFree}); len(conflicts) != 1 || conflicts[0].Port != 43000 {
		t.Errorf("local-only conflicts %+v", conflicts)
	}

	moved := localPorts{}
	if count := moveSuggested(moved, want); count != 2 || !reflect.DeepEqual(moved, localPorts{43000: 43004, 43001: 43005}) {
		t.Errorf("moved %v (%d)", moved, count)
	}
}

// TestCheckMovedPort reports a moved port that's taken with the port
// offload.yml declares, so that moving it again replaces the move.
func TestCheckMovedPort(t *testing.T) {
	folder := newProject(t, map[string]string{manifest.FileName: sandboxManifest})
	moved := localPorts{43000: 43010}
	if err := moved.save(folder); err != nil {
		t.Fatal(err)
	}
	p, err := prepare(folder, parseManifest(t, sandboxManifest), "homelab", stack.Selection{})
	if err != nil {
		t.Fatal(err)
	}
	conflicts := checkPorts(p, p.moved, portProbes{localFree: func(port uint16) bool { return port != 43010 }})
	if len(conflicts) != 1 || conflicts[0].Port != 43010 || conflicts[0].Declared != 43000 || conflicts[0].Process != "web" || conflicts[0].Suggested != 43011 {
		t.Errorf("conflicts %+v", conflicts)
	}
}

func TestFindDeclaredAndParsePort(t *testing.T) {
	m := parseManifest(t, sandboxManifest)
	moved := localPorts{43000: 43010}
	for port, want := range map[uint16]uint16{43000: 43000, 43010: 43000, 45432: 45432} {
		if got, err := findDeclared(m, moved, port); err != nil || got != want {
			t.Errorf("findDeclared(%d) = %d, %v", port, got, err)
		}
	}
	if _, err := findDeclared(m, moved, 5432); err == nil {
		t.Error("a container port isn't a local port")
	}
	for _, value := range []string{"localhost:3000", " 3000"} {
		if port, err := parsePortArgument(value); err != nil || port != 3000 {
			t.Errorf("parsePortArgument(%q) = %d, %v", value, port, err)
		}
	}
	for _, value := range []string{"0", "65536", "-1", "3000;rm", ""} {
		if _, err := parsePortArgument(value); err == nil {
			t.Errorf("parsePortArgument(%q) accepted", value)
		}
	}
}

func TestComposeProjectName(t *testing.T) {
	if got := composeProjectName("My Shop.v2"); got != "myshopv2" {
		t.Errorf("got %q", got)
	}
}
