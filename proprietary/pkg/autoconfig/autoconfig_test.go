// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package autoconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/rocketbyte/offload-runtime/pkg/project"
	"github.com/rocketbyte/offload-runtime/pkg/selection"
	"github.com/rocketbyte/offload-runtime/pkg/url"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/compose"
)

// testProject mirrors a typical web project: an app with live reload and a
// node_modules volume, plus a database with a private port.
const testProject = `
services:
  web:
    image: node:22-alpine
    volumes:
      - ./:/app
      - node_modules:/app/node_modules
      - frontend_modules:/app/frontend/node_modules
    ports:
      - "127.0.0.1:3000:3000"
      - "9229"
  db_main:
    image: postgres:17
    ports:
      - "5432:5432"
      - "8125:8125/udp"
volumes:
  node_modules:
  frontend_modules:
`

// mustPlan parses the Compose content and builds a plan.
func mustPlan(t *testing.T, content string, options Options) *Plan {
	t.Helper()
	parsed, err := compose.Parse([]byte(content), func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal("unable to parse Compose content:", err)
	}
	plan, err := NewPlan(parsed, options)
	if err != nil {
		t.Fatal("unable to create plan:", err)
	}
	return plan
}

func TestNewPlan(t *testing.T) {
	plan := mustPlan(t, testProject, Options{
		Server:           "homelab",
		ProjectDirectory: filepath.Join(t.TempDir(), "My App"),
		ComposeFile:      "docker-compose.yml",
	})

	if plan.ProjectName != "my-app" {
		t.Errorf("project name is %q, expected my-app", plan.ProjectName)
	}
	if plan.RemoteDirectory != "~/offload/my-app" {
		t.Errorf("remote directory is %q", plan.RemoteDirectory)
	}

	expectedForwards := []Forward{
		{Name: "web-3000", Service: "web", LocalPort: 3000, RemoteHost: "127.0.0.1", RemotePort: 3000},
		{Name: "db-main-5432", Service: "db_main", LocalPort: 5432, RemoteHost: "localhost", RemotePort: 5432},
	}
	if diff := cmp.Diff(expectedForwards, plan.Forwards); diff != "" {
		t.Errorf("forwards mismatch (-expected +actual):\n%s", diff)
	}

	// The nested volume should be anchored; node_modules is already a default.
	if !contains(plan.Ignores, "/frontend/node_modules") {
		t.Errorf("missing derived ignore for nested volume: %v", plan.Ignores)
	}
	if !contains(plan.Ignores, "offload.yml.lock") {
		t.Error("lock file is not ignored")
	}
	if strings.Count(strings.Join(plan.Ignores, ","), "node_modules,") > 1 {
		t.Errorf("duplicate ignores: %v", plan.Ignores)
	}

	// Expect warnings for the exposed database port, the UDP port, and the
	// unpublished debugger port, but not for the missing bind mount.
	warnings := strings.Join(plan.Warnings, "\n")
	for _, fragment := range []string{"every network interface", "only TCP", "no fixed host port"} {
		if !strings.Contains(warnings, fragment) {
			t.Errorf("missing warning containing %q in:\n%s", fragment, warnings)
		}
	}
	if strings.Contains(warnings, "bind-mounts") {
		t.Errorf("unexpected bind mount warning:\n%s", warnings)
	}
}

func TestNewPlanWarnsWithoutBindMount(t *testing.T) {
	plan := mustPlan(t, "services:\n  api:\n    build: .\n", Options{
		Server:           "user@10.0.0.5",
		ProjectDirectory: filepath.Join(t.TempDir(), "api"),
		ComposeFile:      "compose.yaml",
	})
	warnings := strings.Join(plan.Warnings, "\n")
	if !strings.Contains(warnings, "bind-mounts") || !strings.Contains(warnings, "No published TCP ports") {
		t.Errorf("expected bind mount and port warnings, got:\n%s", warnings)
	}
}

func TestNewPlanRejectsUnsafeInput(t *testing.T) {
	base := Options{Server: "homelab", ProjectDirectory: t.TempDir(), ComposeFile: "compose.yaml"}
	tests := []struct {
		name   string
		modify func(*Options)
	}{
		{"shell metacharacters in server", func(o *Options) { o.Server = "homelab; rm -rf /" }},
		{"quote in server", func(o *Options) { o.Server = `home"lab` }},
		{"relative project directory", func(o *Options) { o.ProjectDirectory = "p" }},
		{"Compose file outside the project", func(o *Options) { o.ComposeFile = "../compose.yaml" }},
		{"absolute Compose file", func(o *Options) { o.ComposeFile = "/etc/compose.yaml" }},
		{"unclean Compose file path", func(o *Options) { o.ComposeFile = "a/../compose.yaml" }},
		{"shell metacharacters in Compose file", func(o *Options) { o.ComposeFile = "c$(id).yaml" }},
		{"invalid project name", func(o *Options) { o.ProjectName = "My App" }},
		{"unsafe remote root", func(o *Options) { o.RemoteRoot = "~/$(whoami)" }},
	}
	for _, test := range tests {
		options := base
		test.modify(&options)
		if _, err := NewPlan(&compose.Project{}, options); err == nil {
			t.Errorf("%s: expected an error", test.name)
		}
	}
}

func TestSessionNameAndProjectName(t *testing.T) {
	for input, expected := range map[string]string{
		"web-3000":     "web-3000",
		"db_main-5432": "db-main-5432",
		"3d-viewer-80": "svc-3d-viewer-80",
		"API.v2-8080":  "api-v2-8080",
	} {
		name := sessionName(input)
		if name != expected {
			t.Errorf("sessionName(%q) = %q, expected %q", input, name, expected)
		}
		if err := selection.EnsureNameValid(name); err != nil {
			t.Errorf("sessionName(%q) produced invalid name %q: %v", input, name, err)
		}
	}
	for input, expected := range map[string]string{
		"offload-demo": "offload-demo",
		"My App":       "my-app",
		"__private":    "private",
		"!!!":          "project",
	} {
		if name := SanitizeProjectName(input); name != expected {
			t.Errorf("SanitizeProjectName(%q) = %q, expected %q", input, name, expected)
		}
	}
}

// TestRenderLoadsAsProjectFile checks that the generated file is accepted by
// the same strict loader and URL parser that "offload project start" uses.
func TestRenderLoadsAsProjectFile(t *testing.T) {
	plan := mustPlan(t, testProject, Options{
		Server:           "homelab",
		ProjectDirectory: filepath.Join(t.TempDir(), "my-app"),
		ComposeFile:      "docker-compose.yml",
	})

	path := filepath.Join(t.TempDir(), project.DefaultConfigurationFileName)
	if err := os.WriteFile(path, plan.Render(), 0600); err != nil {
		t.Fatal(err)
	}
	configuration, err := project.LoadConfiguration(path)
	if err != nil {
		t.Fatalf("generated file doesn't load: %v\n%s", err, plan.Render())
	}

	session, ok := configuration.Synchronization[syncSessionName]
	if !ok {
		t.Fatal("generated file has no sync session")
	}
	if _, err := url.Parse(session.Alpha, url.Kind_Synchronization, true); err != nil {
		t.Errorf("invalid alpha URL %q: %v", session.Alpha, err)
	}
	beta, err := url.Parse(session.Beta, url.Kind_Synchronization, false)
	if err != nil {
		t.Fatalf("invalid beta URL %q: %v", session.Beta, err)
	}
	if beta.Protocol != url.Protocol_SSH || beta.Host != "homelab" || beta.Path != "~/offload/my-app" {
		t.Errorf("unexpected beta URL: %+v", beta)
	}
	if len(session.Configuration.Ignore.Paths) != len(plan.Ignores) {
		t.Errorf("ignore paths didn't round-trip: %v", session.Configuration.Ignore.Paths)
	}

	if len(configuration.Forwarding) != len(plan.Forwards) {
		t.Fatalf("expected %d forwards, got %d", len(plan.Forwards), len(configuration.Forwarding))
	}
	for name, forward := range configuration.Forwarding {
		if err := selection.EnsureNameValid(name); err != nil {
			t.Errorf("invalid forward name %q: %v", name, err)
		}
		if _, err := url.Parse(forward.Source, url.Kind_Forwarding, true); err != nil {
			t.Errorf("invalid source URL %q: %v", forward.Source, err)
		}
		if _, err := url.Parse(forward.Destination, url.Kind_Forwarding, false); err != nil {
			t.Errorf("invalid destination URL %q: %v", forward.Destination, err)
		}
	}

	expectedAfterCreate := []string{`ssh homelab "cd ~/offload/my-app && docker compose -f docker-compose.yml up -d --build"`}
	if diff := cmp.Diff(expectedAfterCreate, configuration.AfterCreate); diff != "" {
		t.Errorf("afterCreate mismatch (-expected +actual):\n%s", diff)
	}
}

// contains indicates whether or not values contains value.
func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func TestNewPlanGeneratedComposeFile(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "shop")
	plan := mustPlan(t, "services:\n  web:\n    image: node:22\n    volumes: [\"..:/workspace\"]\n    ports: [\"127.0.0.1:3000:3000\"]\n", Options{
		Server:           "homelab",
		ProjectDirectory: directory,
		ComposeFile:      ".offload/compose.yaml",
		ExtraIgnores:     []string{"/.offload/home", "/api/target"},
		Managed:          true,
	})
	if len(plan.Warnings) != 0 {
		t.Errorf("unexpected warnings: %v", plan.Warnings)
	}
	rendered := string(plan.Render())
	for _, expected := range []string{"docker compose -f .offload/compose.yaml up -d --build", "'/.offload/home'", "'/api/target'", ManagedMarker} {
		if !strings.Contains(rendered, expected) {
			t.Errorf("project file doesn't contain %q:\n%s", expected, rendered)
		}
	}
	if !IsManaged(plan.Render()) {
		t.Error("project file isn't marked as managed")
	}
}
