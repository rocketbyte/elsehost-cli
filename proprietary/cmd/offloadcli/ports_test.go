// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/listen"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/stack"
)

const discoveryManifest = `version: 1
services:
  api:
    image: node:22-bookworm
    script: npm run dev
    ports: ["3000"]
  worker:
    image: node:22-bookworm
    script: npm run worker
  db:
    image: postgres:17
`

// preparedProject prepares a project with files, failing the test on error.
func preparedProject(t *testing.T, files map[string]string) (*projectFolder, *prepared) {
	t.Helper()
	folder := newProject(t, files)
	m, err := manifest.Parse(folder.content)
	if err != nil {
		t.Fatal(err)
	}
	p, err := prepare(folder, m, "homelab", stack.Selection{})
	if err != nil {
		t.Fatal(err)
	}
	return folder, p
}

// fastDiscovery shortens port discovery's timings for a test.
func fastDiscovery(t *testing.T) {
	t.Helper()
	timeout, quiet, interval := discoveryTimeout, discoveryQuiet, discoveryInterval
	discoveryTimeout, discoveryQuiet, discoveryInterval = 300*time.Millisecond, 50*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { discoveryTimeout, discoveryQuiet, discoveryInterval = timeout, quiet, interval })
}

// fixedProbe returns the same listeners on every check, and records which
// services were checked.
func fixedProbe(listeners map[string][]listen.Listener, checked *[]string) probeFunc {
	return func(_ context.Context, _, directory, composeFile string, services []string) (map[string][]listen.Listener, error) {
		if directory != "~/offload/my-shop" || composeFile != stack.ComposeFile {
			panic("unexpected probe of " + directory + " " + composeFile)
		}
		*checked = services
		return listeners, nil
	}
}

func TestWatchPorts(t *testing.T) {
	fastDiscovery(t)
	_, p := preparedProject(t, map[string]string{manifest.FileName: discoveryManifest})

	for _, test := range []struct {
		name      string
		listeners map[string][]listen.Listener
		opened    discoveredPorts
		warning   string
	}{
		{
			name:      "declared ports",
			listeners: map[string][]listen.Listener{"api": {{Port: 3000}, {Port: 9229}}},
			opened:    discoveredPorts{},
		},
		{
			name:      "another port",
			listeners: map[string][]listen.Listener{"api": {{Port: 8080}}},
			opened:    discoveredPorts{"api": {{Local: 8080, Container: 8080}}},
		},
		{
			name:      "a service without ports",
			listeners: map[string][]listen.Listener{"api": {{Port: 3000}}, "worker": {{Port: 9000}}},
			opened:    discoveredPorts{"worker": {{Local: 9000, Container: 9000}}},
		},
		{
			name:      "loopback only",
			listeners: map[string][]listen.Listener{"api": {{Port: 3000, Loopback: true}}},
			opened:    discoveredPorts{},
			warning:   "api listens on port 3000 only inside its container",
		},
		{
			name:      "a declared port that isn't used",
			listeners: map[string][]listen.Listener{"api": {{Port: 3001}}},
			opened:    discoveredPorts{"api": {{Local: 3001, Container: 3001}}},
		},
		{
			name:      "not listening",
			listeners: map[string][]listen.Listener{},
			opened:    discoveredPorts{},
			warning:   "api doesn't listen on port 3000 yet",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var checked []string
			result := watchPorts(context.Background(), p, "homelab", fixedProbe(test.listeners, &checked))
			if !reflect.DeepEqual(result.opened, test.opened) {
				t.Errorf("opened = %v, want %v", result.opened, test.opened)
			}
			warnings := strings.Join(result.warnings, "\n")
			if (test.warning == "") != (warnings == "") || !strings.Contains(warnings, test.warning) {
				t.Errorf("warnings = %q, want %q", warnings, test.warning)
			}
			// Databases aren't checked: they're reachable only by the
			// project's services unless offload.yml gives them ports.
			if !reflect.DeepEqual(checked, []string{"api", "worker"}) {
				t.Errorf("checked %v", checked)
			}
		})
	}
}

// TestWatchPortsWaitsForStablePorts checks that a port that's open for only
// one check (such as while a dev server starts) isn't opened.
func TestWatchPortsWaitsForStablePorts(t *testing.T) {
	fastDiscovery(t)
	_, p := preparedProject(t, map[string]string{manifest.FileName: discoveryManifest})
	checks := 0
	probe := func(context.Context, string, string, string, []string) (map[string][]listen.Listener, error) {
		checks++
		if checks == 1 {
			return map[string][]listen.Listener{"api": {{Port: 5555}}}, nil
		}
		return map[string][]listen.Listener{"api": {{Port: 3000}}}, nil
	}
	if result := watchPorts(context.Background(), p, "homelab", probe); len(result.opened) != 0 {
		t.Errorf("opened %v", result.opened)
	}
}

func TestDiscoveredPorts(t *testing.T) {
	folder, p := preparedProject(t, map[string]string{manifest.FileName: discoveryManifest})
	remembered := discoveredPorts{
		"api":    {{Local: 3000, Container: 3000}, {Local: 8080, Container: 8080}},
		"worker": {{Local: 9000, Container: 9000}},
		"db":     {{Local: 5432, Container: 5432}},
		"gone":   {{Local: 7000, Container: 7000}},
	}
	if err := remembered.save(folder); err != nil {
		t.Fatal(err)
	}
	if loaded := loadDiscoveredPorts(folder); !reflect.DeepEqual(loaded, remembered) {
		t.Fatalf("loaded %v, want %v", loaded, remembered)
	}

	// Ports that offload.yml declares, removed services, and images are
	// dropped, and ports in use move.
	reconciled := remembered.reconcile(p.manifest, func(port uint16) bool { return port == 9000 })
	want := discoveredPorts{"api": {{Local: 8080, Container: 8080}}, "worker": {{Local: 9001, Container: 9000}}}
	if !reflect.DeepEqual(reconciled, want) {
		t.Fatalf("reconciled %v, want %v", reconciled, want)
	}

	// The remembered ports run, but offload.yml's own view is unchanged.
	if err := reconciled.save(folder); err != nil {
		t.Fatal(err)
	}
	m := p.manifest
	updated, err := prepare(folder, m, "homelab", stack.Selection{})
	if err != nil {
		t.Fatal(err)
	}
	if got := updated.effective.Services.Get("worker").Ports; !reflect.DeepEqual(got, []string{"9001:9000"}) {
		t.Errorf("worker runs with ports %v", got)
	}
	if got := m.Services.Get("worker").Ports; len(got) != 0 {
		t.Errorf("the manifest changed: worker has ports %v", got)
	}
	if !strings.Contains(string(updated.files.Compose), "127.0.0.1:9001:9000") || len(updated.plan.Forwards) != 3 {
		t.Errorf("remembered ports aren't published or forwarded:\n%s", updated.files.Compose)
	}
	if !strings.Contains(string(updated.session), "/"+stack.DiscoveredPortsFile) {
		t.Error("remembered ports are synced")
	}

	// Declared ports that the service doesn't listen on aren't suggested.
	api, port := m.Services.Get("api"), manifest.Port{Local: 8080, Container: 8080}
	if got := suggestedPorts(api, port, []uint16{3000, 8080}); got != `"3000", "8080"` {
		t.Errorf("suggestion = %s", got)
	}
	if got := suggestedPorts(api, port, []uint16{8080}); got != `"8080"` {
		t.Errorf("suggestion = %s", got)
	}
}

// TestWatchPortsKnownPorts checks that a service that listens only on known
// ports, but not on every declared one, is reported without waiting for the
// timeout.
func TestWatchPortsKnownPorts(t *testing.T) {
	fastDiscovery(t)
	discoveryTimeout = time.Hour
	folder := newProject(t, map[string]string{manifest.FileName: discoveryManifest})
	if err := (discoveredPorts{"api": {{Local: 8080, Container: 8080}}}).save(folder); err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Parse(folder.content)
	if err != nil {
		t.Fatal(err)
	}
	p, err := prepare(folder, m, "homelab", stack.Selection{})
	if err != nil {
		t.Fatal(err)
	}
	var checked []string
	result := watchPorts(context.Background(), p, "homelab", fixedProbe(map[string][]listen.Listener{"api": {{Port: 8080}}}, &checked))
	if len(result.opened) != 0 || len(result.warnings) != 1 ||
		!strings.Contains(result.warnings[0], "api listens on port 8080, but not on 3000") {
		t.Errorf("result = %+v", result)
	}
}
