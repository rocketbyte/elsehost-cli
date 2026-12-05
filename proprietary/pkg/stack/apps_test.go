// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package stack

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

// appsManifest has environments with variables, and apps with their own
// settings, that use each other.
const appsManifest = `version: 1
environments:
  dev:
    env: {APP_ENV: dev, LEVEL: environment}
  test:
    env: {APP_ENV: test, LEVEL: environment}
services:
  dev:
    image: node:22
    resources: {cpus: 2, memory: 4G}
    env: {LEVEL: service, NODE_ENV: development}
    processes:
      web:
        command: echo "web $APP_ENV $LEVEL $NODE_ENV api=${API_URL:-cloud} maps=${MAPS_URL:-cloud}"
        working_dir: apps/web
        environments: {dev: --mode=dev, test: --mode=test}
        env: {LEVEL: process}
        ports: ["3000"]
        uses:
          api: {API_URL: "http://localhost:3003"}
          maps: {MAPS_URL: "http://maps:7000"}
        healthcheck: {test: "curl -fs localhost:3000", interval: 1500ms}
      api:
        command: echo api
        ports: ["3003"]
  maps:
    image: maps:1
`

func appsBuild(t *testing.T) (*manifest.Manifest, *Files) {
	t.Helper()
	m, err := manifest.Parse([]byte(appsManifest))
	if err != nil {
		t.Fatal(err)
	}
	files, err := Build(m, Options{ProjectName: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	return m, files
}

// TestAppSettingsLayers runs an app's generated command after the
// entrypoint's environment script: the service's env, then the
// environment's, then the process's own, then what it uses that runs.
func TestAppSettingsLayers(t *testing.T) {
	_, files := appsBuild(t)
	var config processCompose
	if err := yaml.Unmarshal(files.Processes[processesConfig("dev")], &config); err != nil {
		t.Fatal(err)
	}
	web := config.Processes["web"]
	if web.WorkingDir != "/workspace/apps/web" {
		t.Errorf("working_dir %q", web.WorkingDir)
	}
	if probe := web.ReadinessProbe; probe == nil || probe.Exec.Command != "curl -fs localhost:3000" ||
		probe.PeriodSeconds != 2 || probe.InitialDelaySeconds != 5 || probe.FailureThreshold != defaultHealthRetries {
		t.Errorf("readiness probe %+v", probe)
	}
	if config.Processes["api"].ReadinessProbe != nil || config.Processes["api"].WorkingDir != "" {
		t.Errorf("api has settings it doesn't declare: %+v", config.Processes["api"])
	}

	environments := filepath.Join(t.TempDir(), "environments.sh")
	if err := os.WriteFile(environments, files.Environments, 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(environment, running string) string {
		t.Helper()
		// The group trap is tested on its own; here it would stop the test.
		command := exec.Command("sh", "-c", ". \"$1\"\n"+strings.TrimPrefix(web.Command, reapGroup), "-", environments)
		command.Env = append(os.Environ(), "OFFLOAD_ENVIRONMENT="+environment, "OFFLOAD_RUNNING="+running,
			"LEVEL=service", "NODE_ENV=development", "API_URL=", "MAPS_URL=")
		output, err := command.Output()
		if err != nil {
			t.Fatalf("%v\n%s", err, web.Command)
		}
		return strings.TrimSpace(string(output))
	}
	for _, test := range []struct{ environment, running, want string }{
		{"test", "dev web", "web test process development api=cloud maps=cloud --mode=test"},
		{"dev", "dev web api", "web dev process development api=http://localhost:3003 maps=cloud --mode=dev"},
		{"dev", "maps dev web api", "web dev process development api=http://localhost:3003 maps=http://maps:7000 --mode=dev"},
		// A name that contains another isn't it.
		{"dev", "dev web api-v2", "web dev process development api=cloud maps=cloud --mode=dev"},
	} {
		if got := run(test.environment, test.running); got != test.want {
			t.Errorf("%s, running %q: got %q, want %q", test.environment, test.running, got, test.want)
		}
	}
}

// TestRunningApps passes what runs to containers when an app uses another,
// and limits the resources of containers.
func TestRunningApps(t *testing.T) {
	m, files := appsBuild(t)
	var compose struct {
		Services map[string]struct {
			CPUs        float64           `yaml:"cpus"`
			MemLimit    string            `yaml:"mem_limit"`
			Environment map[string]string `yaml:"environment"`
			Ports       []string          `yaml:"ports"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(files.Compose, &compose); err != nil {
		t.Fatal(err)
	}
	dev := compose.Services["dev"]
	if dev.CPUs != 2 || dev.MemLimit != "4g" || dev.Environment[runningVariable] != "${OFFLOAD_RUNNING:-}" {
		t.Errorf("dev: %+v", dev)
	}
	// Processes' ports open with the service's.
	if !reflect.DeepEqual(dev.Ports, []string{"127.0.0.1:3000:3000", "127.0.0.1:3003:3003"}) {
		t.Errorf("ports %v", dev.Ports)
	}
	if _, ok := files.Outputs()[EnvironmentsScript]; !ok {
		t.Error("the environments script isn't written")
	}

	resolved, err := Resolve(m, Selection{Only: []string{"web"}, Environment: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if got := resolved.Variables("dev"); !reflect.DeepEqual(got, []string{"OFFLOAD_ENVIRONMENT=test", "OFFLOAD_SELECTED_DEV='web'", "OFFLOAD_RUNNING='dev web'"}) {
		t.Errorf("variables %v", got)
	}
	// Only processes that are chosen own their ports.
	if owners := PortOwners(m.Services.Get("dev")); owners[3000] != "web" || owners[3003] != "api" {
		t.Errorf("owners %v", owners)
	}

	// Starting api tells the running sandbox, and restarts web, which uses
	// it; the new process reads the list when it starts.
	lines := strings.Join(RunningScript(m, []string{"dev", "web", "api"}, []string{"api"}), "\n")
	for _, want := range []string{
		`if running dev; then compose exec -T --user "$(owner dev)" dev sh -c 'printf "%s\n" "$1" >/tmp/offload-running' - 'dev`,
		"processes dev restart web >/dev/null; fi",
	} {
		if !strings.Contains(lines, want) {
			t.Errorf("missing %q in:\n%s", want, lines)
		}
	}
	if strings.Contains(lines, "restart api") {
		t.Errorf("the app that changed is restarted:\n%s", lines)
	}

	// Without uses, containers aren't told, and nothing restarts.
	plain, err := manifest.Parse([]byte("version: 1\nservices:\n  dev:\n    image: node:22\n    processes: {web: echo web}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if lines := RunningScript(plain, []string{"dev", "web"}, []string{"web"}); lines != nil {
		t.Errorf("lines %v", lines)
	}
	resolved, _ = Resolve(plain, Selection{})
	if got := resolved.Variables("dev"); len(got) != 0 {
		t.Errorf("variables %v", got)
	}
}

// TestEjectRefusesAppSettings keeps eject from dropping settings that
// Compose files can't express.
func TestEjectRefusesAppSettings(t *testing.T) {
	m, err := manifest.Parse([]byte("version: 1\nenvironments: {dev: {env: {A: b}}}\nservices:\n  web:\n    image: node:22\n    script: npm start\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Build(m, Options{ProjectName: "shop", Eject: true}); err == nil || !strings.Contains(err.Error(), "can't be ejected") {
		t.Errorf("error %v", err)
	}
}

// TestDockerComposeAcceptsAppSettings checks the Compose file of apps with
// limits and uses with Docker Compose itself.
func TestDockerComposeAcceptsAppSettings(t *testing.T) {
	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("Docker Compose isn't installed")
	}
	_, files := appsBuild(t)
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, Dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ComposeFile), files.Compose, 0o644); err != nil {
		t.Fatal(err)
	}
	check := exec.Command("docker", "compose", "-f", ComposeFile, "config", "--format", "json")
	check.Dir = project
	check.Env = append(os.Environ(), "OFFLOAD_RUNNING=dev web")
	output, err := check.Output()
	if err != nil {
		t.Fatalf("docker compose rejected the file: %v\n%s", err, files.Compose)
	}
	// Docker Compose indents its JSON in newer versions; compare it compact.
	var compact bytes.Buffer
	if err := json.Compact(&compact, output); err != nil {
		t.Fatalf("docker compose printed invalid JSON: %v\n%s", err, output)
	}
	text := compact.String()
	for _, want := range []string{`"OFFLOAD_RUNNING":"dev web"`, `"cpus":2`, `"mem_limit":"4294967296"`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %s in:\n%s", want, text)
		}
	}
}
