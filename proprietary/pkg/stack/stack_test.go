// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package stack

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/manifest"
)

const sample = `version: 1
hooks:
  before_start:
    - ./scripts/migrate.sh
    - local: npm run codegen
  before_stop: [echo "bye $USER"]
sync:
  ignore: [/uploads]
services:
  install:
    image: node:22-bookworm
    script: pnpm install --frozen-lockfile
    once: true
  web:
    image: node:22-bookworm
    working_dir: apps/web
    install: pnpm install
    install_watch: [package.json, pnpm-lock.yaml]
    before: [pnpm prisma generate]
    script: pnpm dev --port $PORT
    ports: ["8080:3000"]
    env: {PASSWORD: "a$b"}
    env_file: [.env]
    depends_on: [install, db, api]
  tools:
    image: debian:bookworm
    script: apt-get update && sleep infinity
    user: root
  api:
    build: {context: api, dockerfile: Dockerfile.dev, target: dev}
    command: ./serve --watch
    ports: ["4000"]
  db:
    image: postgres:17
    env: {POSTGRES_PASSWORD: app}
    volumes: ["db-data:/var/lib/postgresql/data", "./db/init:/docker-entrypoint-initdb.d:ro"]
    healthcheck: pg_isready -U app
  off:
    enabled: false
    image: redis:7
`

// buildSample builds the sample manifest and decodes its Compose file.
func buildSample(t *testing.T, options Options) (*Files, map[string]any) {
	t.Helper()
	m, err := manifest.Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	files, err := Build(m, options)
	if err != nil {
		t.Fatal(err)
	}
	var compose map[string]any
	if err := yaml.Load(files.Compose, &compose); err != nil {
		t.Fatalf("invalid Compose file: %v\n%s", err, files.Compose)
	}
	return files, compose
}

// service returns a service from a decoded Compose file.
func service(t *testing.T, compose map[string]any, name string) map[string]any {
	t.Helper()
	services := compose["services"].(map[string]any)
	definition, ok := services[name].(map[string]any)
	if !ok {
		t.Fatalf("no service %q in %v", name, services)
	}
	return definition
}

func TestScriptService(t *testing.T) {
	files, compose := buildSample(t, Options{ProjectName: "shop"})
	if files.ComposeFile != ComposeFile || files.Entrypoint == nil {
		t.Fatalf("unexpected files: %+v", files)
	}
	web := service(t, compose, "web")
	expect := map[string]any{
		"image":       "node:22-bookworm",
		"working_dir": "/workspace/apps/web",
		"init":        true,
		"restart":     "unless-stopped",
	}
	for key, want := range expect {
		if web[key] != want {
			t.Errorf("web.%s = %v, want %v", key, web[key], want)
		}
	}
	text := string(files.Compose)
	for _, want := range []string{
		"      - /bin/sh\n      - /workspace/.elsehost/entrypoint.sh\n",
		"      - pnpm prisma generate\n      - pnpm dev --port $$PORT\n",
		"      - ..:/workspace\n",
		"      PASSWORD: a$$b\n",
		"      - 127.0.0.1:8080:3000\n",
		"    env_file:\n      - ../.env\n",
		"      OFFLOAD_INSTALL_FILES: |-\n        package.json\n        pnpm-lock.yaml\n",
		"      - no-new-privileges:true\n",
		"    cap_drop:\n      - ALL\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("Compose file lacks %q:\n%s", want, text)
		}
	}
	conditions := web["depends_on"].(map[string]any)
	for name, want := range map[string]string{"install": "service_completed_successfully", "db": "service_healthy", "api": "service_started"} {
		if got := conditions[name].(map[string]any)["condition"]; got != want {
			t.Errorf("depends_on.%s = %v, want %v", name, got, want)
		}
	}
	if install := service(t, compose, "install"); install["restart"] != "no" {
		t.Errorf("one-off task restarts: %v", install["restart"])
	}
	tools := service(t, compose, "tools")
	if _, dropped := tools["cap_drop"]; dropped || tools["environment"].(map[string]any)["OFFLOAD_USER"] != "root" {
		t.Errorf("root service configured as %v", tools)
	}
}

func TestContainerServices(t *testing.T) {
	_, compose := buildSample(t, Options{ProjectName: "shop"})
	api := service(t, compose, "api")
	build := api["build"].(map[string]any)
	if build["context"] != "../api" || build["dockerfile"] != "Dockerfile.dev" || build["target"] != "dev" || api["command"] != "./serve --watch" {
		t.Errorf("api configured as %v", api)
	}
	if _, mounted := api["volumes"]; mounted {
		t.Error("build service has the project mounted without declaring it")
	}
	db := service(t, compose, "db")
	if volumes := db["volumes"].([]any); volumes[0] != "db-data:/var/lib/postgresql/data" || volumes[1] != "../db/init:/docker-entrypoint-initdb.d:ro" {
		t.Errorf("db volumes are %v", volumes)
	}
	if _, declared := compose["volumes"].(map[string]any)["db-data"]; !declared {
		t.Error("named volume isn't declared")
	}
	check := db["healthcheck"].(map[string]any)
	if test := check["test"].([]any); test[0] != "CMD-SHELL" || test[1] != "pg_isready -U app" || check["interval"] != "2s" {
		t.Errorf("health check is %v", check)
	}
	if _, present := compose["services"].(map[string]any)["off"]; present {
		t.Error("disabled service generated")
	}
}

// TestHealthcheckStartInterval checks that services are checked often only
// until they're ready, unless the manifest sets how often.
func TestHealthcheckStartInterval(t *testing.T) {
	for name, test := range map[string]struct {
		check manifest.Healthcheck
		want  composeHealthcheck
	}{
		"defaults": {
			manifest.Healthcheck{Test: "ok"},
			composeHealthcheck{Interval: "30s", Timeout: "5s", Retries: 3, StartPeriod: "2m0s", StartInterval: "2s"},
		},
		"own interval": {
			manifest.Healthcheck{Test: "ok", Interval: "10s", StartPeriod: "30s"},
			composeHealthcheck{Interval: "10s", Timeout: "5s", Retries: 60, StartPeriod: "30s"},
		},
		"short start period": {
			manifest.Healthcheck{Test: "ok", StartPeriod: "10s", Retries: 7},
			composeHealthcheck{Interval: "30s", Timeout: "5s", Retries: 7, StartPeriod: "2m0s", StartInterval: "2s"},
		},
		"long start period": {
			manifest.Healthcheck{Test: "ok", StartPeriod: "10m"},
			composeHealthcheck{Interval: "30s", Timeout: "5s", Retries: 3, StartPeriod: "10m", StartInterval: "2s"},
		},
	} {
		test.want.Test = []string{"CMD-SHELL", "ok"}
		if got := healthcheck(&test.check, true); !reflect.DeepEqual(*got, test.want) {
			t.Errorf("%s: %+v, want %+v", name, *got, test.want)
		}
		if got := healthcheck(&test.check, false); got.StartInterval != "" {
			t.Errorf("%s: uses a start interval, which the server doesn't support", name)
		}
	}
	files, _ := buildSample(t, Options{ProjectName: "shop", StartInterval: true})
	if !strings.Contains(string(files.Compose), "start_interval: 2s") {
		t.Error("the Compose file lacks the start interval")
	}
}

// TestLogsAreLimited checks that no container's log grows without limit.
func TestLogsAreLimited(t *testing.T) {
	_, compose := buildSample(t, Options{ProjectName: "shop"})
	for name := range compose["services"].(map[string]any) {
		logging, _ := service(t, compose, name)["logging"].(map[string]any)
		options, _ := logging["options"].(map[string]any)
		if options["max-size"] != "10m" || options["max-file"] != "3" {
			t.Errorf("%s logs with %v", name, logging)
		}
	}
}

func TestHooksAndIgnores(t *testing.T) {
	files, _ := buildSample(t, Options{ProjectName: "shop"})
	if len(files.Hooks) != 3 {
		t.Fatalf("hooks are %+v", files.Hooks)
	}
	if step := files.Hooks[0]; step.Phase != BeforeStart || step.Local || step.Script != ".elsehost/hooks/before_start-1.sh" {
		t.Errorf("first hook is %+v", step)
	}
	if step := files.Hooks[1]; !step.Local || step.Script != "" || step.Command != "npm run codegen" {
		t.Errorf("local hook is %+v", step)
	}
	if len(files.Scripts) != 2 {
		t.Errorf("scripts are %v", files.ScriptPaths())
	}
	for _, want := range []string{"/.elsehost/home", "/.elsehost/session.yml", "/uploads"} {
		found := false
		for _, ignore := range files.Ignores {
			found = found || ignore == want
		}
		if !found {
			t.Errorf("ignores %v lack %q", files.Ignores, want)
		}
	}
}

func TestHookScriptKeepsCommandsLiteral(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	project := t.TempDir()
	command := `printf '%s|%s\n' "it's" "$GREETING" > out.txt`
	script := filepath.Join(project, ".offload", "hooks", "after_start-1.sh")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, hookScript(AfterStart, 0, command), 0o755); err != nil {
		t.Fatal(err)
	}
	run := exec.Command("/bin/sh", script)
	run.Env = append(os.Environ(), "GREETING=hello $world")
	run.Dir = t.TempDir() // The script must move to the project root itself.
	output, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("hook failed: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "offload: after_start: "+command) {
		t.Errorf("hook didn't announce its command:\n%s", output)
	}
	if result, _ := os.ReadFile(filepath.Join(project, "out.txt")); string(result) != "it's|hello $world\n" {
		t.Errorf("hook wrote %q", result)
	}
}

func TestEjectAndComposeManifests(t *testing.T) {
	files, compose := buildSample(t, Options{ProjectName: "shop", Eject: true})
	if files.ComposeFile != EjectedComposeFile || !bytes.Contains(files.Compose, []byte("eh eject")) {
		t.Errorf("ejected files are %+v", files)
	}
	if web := service(t, compose, "web"); web["entrypoint"].([]any)[1] != "/workspace/docker/dev-entrypoint.sh" {
		t.Errorf("ejected entrypoint is %v", web["entrypoint"])
	}
	if !strings.Contains(string(files.Compose), "      - .:/workspace\n") {
		t.Error("ejected Compose file doesn't mount the project root")
	}

	m, err := manifest.Parse([]byte("version: 1\ncompose: docker/compose.yaml\nhooks: {after_start: [make seed]}\n"))
	if err != nil {
		t.Fatal(err)
	}
	own, err := Build(m, Options{ProjectName: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	if files.Stop != nil || !strings.Contains(string(own.Stop), "docker compose -f 'docker/compose.yaml' ") {
		t.Errorf("stop scripts are %q (ejected) and %q", files.Stop, own.Stop)
	}
	if own.ComposeFile != "docker/compose.yaml" || own.Compose != nil || own.Entrypoint != nil || len(own.Hooks) != 1 {
		t.Errorf("Compose manifest files are %+v", own)
	}
	if _, err := Build(m, Options{ProjectName: "shop", Eject: true}); err == nil {
		t.Error("ejecting a Compose manifest succeeded")
	}
}

func TestInvalidInput(t *testing.T) {
	m := &manifest.Manifest{Version: 1, Services: manifest.Services{{Name: "web", Script: "x"}}}
	if _, err := Build(m, Options{ProjectName: "shop"}); err == nil {
		t.Error("invalid manifest accepted")
	}
	m.Services[0].Image = "node:22"
	if _, err := Build(m, Options{ProjectName: "Bad Name"}); err == nil {
		t.Error("invalid project name accepted")
	}
}

// TestDockerComposeAcceptsOutput checks generated files with Docker Compose
// itself, when it's installed.
func TestDockerComposeAcceptsOutput(t *testing.T) {
	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("Docker Compose isn't installed")
	}
	files, _ := buildSample(t, Options{ProjectName: "shop", StartInterval: true})
	project := t.TempDir()
	for _, folder := range []string{Dir, "api", "apps/web", "db/init"} {
		if err := os.MkdirAll(filepath.Join(project, folder), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(project, ".env"), []byte("A=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ComposeFile), files.Compose, 0o644); err != nil {
		t.Fatal(err)
	}
	check := exec.Command("docker", "compose", "-f", ComposeFile, "config", "--quiet")
	check.Dir = project
	if output, err := check.CombinedOutput(); err != nil {
		t.Fatalf("docker compose rejected the file: %v\n%s\n%s", err, output, files.Compose)
	}
}

func TestEntrypointRunsStepsAndSkipsUnchangedInstalls(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("sha256sum isn't installed")
	}
	if os.Geteuid() == 0 {
		t.Skip("runs as a regular user")
	}
	dir := t.TempDir()
	entrypoint := filepath.Join(dir, "entrypoint.sh")
	if err := os.WriteFile(entrypoint, []byte(entrypointScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "deps.txt"), []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func() string {
		t.Helper()
		command := exec.Command("/bin/sh", entrypoint, "echo setup >> log", `echo "script $OFFLOAD_SERVICE" >> log`)
		command.Dir = dir
		command.Env = append(os.Environ(), "HOME="+filepath.Join(dir, "home"), "OFFLOAD_SERVICE=web",
			"OFFLOAD_INSTALL=echo installed >> log", "OFFLOAD_INSTALL_FILES=deps.txt\nmissing.txt")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("entrypoint failed: %v\n%s", err, output)
		}
		return string(output)
	}
	run()
	if output := run(); !strings.Contains(output, "install skipped") {
		t.Errorf("unchanged install ran again:\n%s", output)
	}
	if err := os.WriteFile(filepath.Join(dir, "deps.txt"), []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	run()
	log, _ := os.ReadFile(filepath.Join(dir, "log"))
	want := "installed\nsetup\nscript web\nsetup\nscript web\ninstalled\nsetup\nscript web\n"
	if string(log) != want {
		t.Errorf("steps ran as:\n%s\nwant:\n%s", log, want)
	}
}

func TestProcessesService(t *testing.T) {
	m, err := manifest.Parse([]byte(`version: 1
services:
  dev:
    image: node:22-bookworm
    before: [pnpm build]
    processes:
      web: pnpm --filter web dev
      api: PORT=4000 pnpm --filter api dev
    ports: ["3000", "4000"]
`))
	if err != nil {
		t.Fatal(err)
	}
	files, err := Build(m, Options{ProjectName: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	var compose map[string]any
	if err := yaml.Load(files.Compose, &compose); err != nil {
		t.Fatal(err)
	}
	dev := service(t, compose, "dev")
	if command := fmt.Sprint(dev["command"]); command != "[pnpm build]" {
		t.Errorf("command = %s, want only the setup steps", command)
	}
	environment := dev["environment"].(map[string]any)
	if got := environment["OFFLOAD_PROCESSES"]; got != "/workspace/.elsehost/processes/dev.yaml" {
		t.Errorf("OFFLOAD_PROCESSES = %v", got)
	}
	if files.Tools == nil || !slices.Contains(files.Ignores, "/"+ToolsDir) {
		t.Errorf("process-compose isn't installed, or its folder is synced (ignores %v)", files.Ignores)
	}

	// The configuration runs each command as written: no $ expansion or
	// templates, a POSIX shell, and a restart whenever a process exits.
	var config map[string]any
	if err := yaml.Load(files.Processes[ProcessesDir+"/dev.yaml"], &config); err != nil {
		t.Fatalf("invalid configuration: %v\n%s", err, files.Processes)
	}
	if config["is_strict"] != true || config["disable_env_expansion"] != true ||
		fmt.Sprint(config["shell"]) != "map[shell_argument:-c shell_command:sh]" {
		t.Errorf("configuration = %v", config)
	}
	api := config["processes"].(map[string]any)["api"].(map[string]any)
	if api["command"] != reapGroup+"PORT=4000 pnpm --filter api dev" || api["is_template_disabled"] != true ||
		fmt.Sprint(api["availability"]) != "map[backoff_seconds:2 restart:always]" {
		t.Errorf("api = %v", api)
	}

	// Processes can't be ejected yet.
	if _, err := Build(m, Options{ProjectName: "shop", Eject: true}); err == nil || !strings.Contains(err.Error(), "can't be ejected") {
		t.Errorf("eject: %v", err)
	}
}
