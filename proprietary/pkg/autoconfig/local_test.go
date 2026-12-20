// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package autoconfig

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rocketbyte/offload-runtime/pkg/project"
	"github.com/rocketbyte/offload-runtime/pkg/url"
)

// skipOnWindows skips a test of running on this computer, which Windows
// doesn't support (see TestLocalPlanRefusedOnWindows).
func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("this computer runs projects on macOS and Linux only")
	}
}

func TestLocalPlanRefusedOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows refuses local plans")
	}
	_, err := NewPlan(nil, Options{Server: "local", ProjectDirectory: filepath.Join(t.TempDir(), "my-app"), ComposeFile: "docker-compose.yml"})
	if err == nil || !strings.Contains(err.Error(), "macOS and Linux") {
		t.Fatalf("a local plan on Windows: %v", err)
	}
}

func TestLocalPlan(t *testing.T) {
	skipOnWindows(t)
	plan := mustPlan(t, testProject, Options{
		Server:           "local",
		ProjectDirectory: filepath.Join(t.TempDir(), "my-app"),
		ComposeFile:      "docker-compose.yml",
	})
	if !plan.Local() {
		t.Fatal("a plan for \"local\" isn't local")
	}
	// Ports are still described, so that they can be shown and shared.
	if len(plan.Forwards) == 0 {
		t.Fatal("the plan lists no ports")
	}

	hooks := plan.SessionHooks()
	for _, command := range append(append(hooks.BeforeCreate, hooks.AfterCreate...), hooks.BeforeTerminate...) {
		if strings.Contains(command, "ssh ") {
			t.Errorf("a local plan uses ssh: %q", command)
		}
	}
	if want := `sh -c "mkdir -p ~/offload/my-app && cd ~/offload/my-app && if [ -d .offload ]; then mkdir -p .elsehost; if [ -d .offload/home ] && [ ! -e .elsehost/home ]; then mv .offload/home .elsehost/home; fi; if [ -d .offload/bin ] && [ ! -e .elsehost/bin ]; then mv .offload/bin .elsehost/bin; fi; rm -rf -- .offload; fi"`; hooks.BeforeCreate[0] != want {
		t.Errorf("beforeCreate = %q, want %q", hooks.BeforeCreate[0], want)
	}

	path := filepath.Join(t.TempDir(), project.DefaultConfigurationFileName)
	if err := os.WriteFile(path, plan.Render(), 0600); err != nil {
		t.Fatal(err)
	}
	configuration, err := project.LoadConfiguration(path)
	if err != nil {
		t.Fatalf("generated file doesn't load: %v\n%s", err, plan.Render())
	}
	// Docker publishes the ports on this computer, so nothing is forwarded.
	if len(configuration.Forwarding) != 0 {
		t.Errorf("a local plan forwards ports: %v", configuration.Forwarding)
	}
	beta, err := url.Parse(configuration.Synchronization[syncSessionName].Beta, url.Kind_Synchronization, false)
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	if beta.Protocol != url.Protocol_Local || beta.Path != filepath.Join(home, "offload", "my-app") {
		t.Errorf("sync beta = %v %q, want a local ~/offload/my-app", beta.Protocol, beta.Path)
	}
}
