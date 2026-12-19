// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package autoconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rocketbyte/offload-runtime/pkg/project"
	"github.com/rocketbyte/offload-runtime/pkg/url"
)

func TestLocalPlan(t *testing.T) {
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
	if want := `sh -c "mkdir -p ~/offload/my-app"`; hooks.BeforeCreate[0] != want {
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
