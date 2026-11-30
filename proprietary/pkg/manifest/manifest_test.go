// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package manifest

import (
	"reflect"
	"strings"
	"testing"
)

const fullManifest = `version: 1
name: shop
hooks:
  before_start:
    - ./scripts/migrate.sh
    - local: npm run codegen
  before_stop: [./scripts/backup.sh]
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
    install_watch: [package.json]
    before: [pnpm prisma generate]
    script: pnpm dev --host 0.0.0.0
    ports: ["8080:3000", 9229]
    env:
      PORT: 3000
      PASSWORD: a$b
    env_file: [.env]
    depends_on: [install, db]
  api:
    build: ./api
    command: ./serve --watch
    ports: ["4000"]
  db:
    image: postgres:17
    env: {POSTGRES_PASSWORD: app}
    volumes: ["db-data:/var/lib/postgresql/data", "./db/init:/docker-entrypoint-initdb.d:ro"]
    healthcheck: pg_isready -U app
  worker:
    enabled: false
    build: {context: ., dockerfile: Dockerfile.dev, target: dev}
`

func TestParseFullManifest(t *testing.T) {
	m, err := Parse([]byte(fullManifest))
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "shop" || len(m.Services) != 5 {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	names := []string{}
	for _, service := range m.Services {
		names = append(names, service.Name)
	}
	if want := []string{"install", "web", "api", "db", "worker"}; !reflect.DeepEqual(names, want) {
		t.Errorf("services out of order: %v", names)
	}
	if hook := m.Hooks.BeforeStart[1]; !hook.Local || hook.Run != "npm run codegen" {
		t.Errorf("local hook parsed as %+v", hook)
	}
	web := m.Services.Get("web")
	if web.Mode() != ModeScript || web.Env["PORT"] != "3000" || web.Env["PASSWORD"] != "a$b" {
		t.Errorf("web parsed as %+v", web)
	}
	if ports := web.ParsedPorts(); !reflect.DeepEqual(ports, []Port{{8080, 3000}, {9229, 9229}}) {
		t.Errorf("ports parsed as %v", ports)
	}
	if api := m.Services.Get("api"); api.Mode() != ModeBuild || api.Build.Context != "./api" {
		t.Errorf("api parsed as %+v", api)
	}
	db := m.Services.Get("db")
	if db.Mode() != ModeImage || db.Healthcheck.Test != "pg_isready -U app" {
		t.Errorf("db parsed as %+v", db)
	}
	if volumes := db.ParsedVolumes(); volumes[0].Name != "db-data" || volumes[1].Source != "db/init" || !volumes[1].ReadOnly {
		t.Errorf("volumes parsed as %+v", volumes)
	}
	if worker := m.Services.Get("worker"); worker.IsEnabled() || worker.Build.Target != "dev" {
		t.Errorf("worker parsed as %+v", worker)
	}
	if len(m.Services.Enabled()) != 4 {
		t.Error("disabled service counted as enabled")
	}
}

// problemsOf parses content that must be invalid and returns its problems.
func problemsOf(t *testing.T, content string) []Problem {
	t.Helper()
	_, err := Parse([]byte(content))
	problems := Problems(err)
	if len(problems) == 0 {
		t.Fatalf("expected problems, got %v", err)
	}
	return problems
}

// expectProblem fails unless a problem has the path, mentions the text, and
// (if line isn't zero) is on the line.
func expectProblem(t *testing.T, problems []Problem, path, text string, line int) {
	t.Helper()
	for _, problem := range problems {
		if problem.Path == path && strings.Contains(problem.Message, text) && (line == 0 || problem.Line == line) {
			return
		}
	}
	t.Errorf("no problem at %q (line %d) mentioning %q in:\n%v", path, line, text, problems)
}

func TestParseProblems(t *testing.T) {
	tests := []struct {
		name    string
		content string
		path    string
		text    string
		line    int
	}{
		{"unknown field", "version: 1\nservices:\n  web:\n    image: node:22\n    scrpit: pnpm dev\n", "", `unknown field "scrpit"`, 5},
		{"wrong type", "version: 1\nservices:\n  web:\n    image: node:22\n    script: x\n    ports: 3000\n", "", "expected a list", 6},
		{"unknown hook field", "version: 1\nhooks:\n  before_start:\n    - remote: x\nservices: {a: {image: x}}\n", "", `unknown field "remote"`, 4},
		{"invalid port", "version: 1\nservices:\n  web:\n    image: node:22\n    script: x\n    ports: [\"70000\"]\n", "services.web.ports[0]", "1 to 65535", 6},
		{"newer version", "version: 2\nservices: {a: {image: x}}\n", "version", "reads version 1", 1},
		{"missing version", "name: x\nservices: {a: {image: x}}\n", "version", "version: 1", 0},
		{"script without toolchain", "version: 1\nservices:\n  web:\n    script: pnpm dev\n", "services.web.image", "image or build", 3},
		{"nothing to run", "version: 1\nservices:\n  web: {}\n", "services.web", "set \"script\"", 3},
		{"script and command", "version: 1\nservices:\n  web: {image: x, script: a, command: b}\n", "services.web.command", "not both", 0},
		{"script-only field", "version: 1\nservices:\n  db: {image: postgres:17, install: x}\n", "services.db.install", "only applies to script services", 0},
		{"invalid name", "version: 1\nservices:\n  Web App: {image: x}\n", "services.Web App", "lowercase", 3},
		{"duplicate local port", "version: 1\nservices:\n  a: {image: x, ports: [\"3000\"]}\n  b: {image: y, ports: [\"3000:80\"]}\n", "services.b.ports[0]", "also used by service \"a\"", 4},
		{"unknown dependency", "version: 1\nservices:\n  web: {image: x, depends_on: [db]}\n", "services.web.depends_on[0]", `no service named "db"`, 0},
		{"cycle", "version: 1\nservices:\n  a: {image: x, depends_on: [b]}\n  b: {image: x, depends_on: [a]}\n", "services.a.depends_on", "a → b → a", 0},
		{"escaping path", "version: 1\nservices:\n  web: {image: x, script: y, working_dir: ../other}\n", "services.web.working_dir", "outside the project", 0},
		{"absolute bind", "version: 1\nservices:\n  web: {image: x, volumes: [\"/etc:/etc\"]}\n", "services.web.volumes[0]", "relative", 0},
		{"compose and services", "version: 1\ncompose: compose.yaml\nservices: {a: {image: x}}\n", "compose", "not both", 2},
		{"empty", "version: 1\n", "services", "nothing to run", 0},
		{"disabled dependency", "version: 1\nservices:\n  db: {image: x, enabled: false}\n  web: {image: y, depends_on: [db]}\n", "services.web.depends_on[0]", "disabled", 0},
		{"bad duration", "version: 1\nservices:\n  db: {image: x, healthcheck: {test: ok, interval: soon}}\n", "services.db.healthcheck.interval", "duration", 0},
		{"bad env name", "version: 1\nservices:\n  db: {image: x, env: {\"BAD-NAME\": x}}\n", "services.db.env.BAD-NAME", "variable name", 0},
		{"empty hook", "version: 1\nhooks: {after_start: [\"\"]}\nservices: {a: {image: x}}\n", "hooks.after_start[0]", "empty", 0},
		{"syntax error", "version: 1\nservices:\n  web: [\n", "", "did not find", 3},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			expectProblem(t, problemsOf(t, test.content), test.path, test.text, test.line)
		})
	}
}

func TestDisabledServicesMayDependOnDisabledServices(t *testing.T) {
	content := "version: 1\nservices:\n  db: {image: x, enabled: false}\n  web: {image: y, enabled: false, depends_on: [db]}\n  other: {image: z}\n"
	if _, err := Parse([]byte(content)); err != nil {
		t.Fatal(err)
	}
}

func TestComposeManifest(t *testing.T) {
	m, err := Parse([]byte("version: 1\ncompose: docker/compose.yaml\nhooks:\n  before_start: [make seed]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if m.Compose != "docker/compose.yaml" || len(m.Hooks.BeforeStart) != 1 {
		t.Errorf("unexpected manifest: %+v", m)
	}
}

func TestIsManifest(t *testing.T) {
	if !IsManifest([]byte("version: 1\nservices: {}\n")) {
		t.Error("manifest not recognized")
	}
	session := "beforeCreate:\n  - ssh homelab \"mkdir -p ~/offload/x\"\nsync:\n  code:\n    alpha: .\n"
	if IsManifest([]byte(session)) {
		t.Error("session-format file treated as a manifest")
	}
	if IsManifest([]byte("{{ not yaml")) {
		t.Error("invalid YAML treated as a manifest")
	}
}

func TestMarshalRoundTripWithComments(t *testing.T) {
	m, err := Parse([]byte(fullManifest))
	if err != nil {
		t.Fatal(err)
	}
	data, err := Marshal(m, MarshalOptions{
		Header:   "Created by \"offload init\".\n\nEdit freely.",
		Footer:   "example:\n  image: x",
		Comments: map[string]string{"services.web.ports": "TODO(offload): framework default", "services.db.image": "pinned"},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{
		"# Created by \"offload init\".\n#\n# Edit freely.\n\nversion: 1\n",
		"    ports: # TODO(offload): framework default\n",
		"    image: postgres:17 # pinned\n",
		"    - local: npm run codegen\n",
		"version: 1\nname: shop\n\nhooks:\n",
		"      - \"8080:3000\"\n",
		"    build: ./api\n",
		"    healthcheck: pg_isready -U app\n",
		"\n  web:\n",
		"# example:\n#   image: x\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
	again, err := Parse(data)
	if err != nil {
		t.Fatalf("output doesn't parse: %v\n%s", err, text)
	}
	if !reflect.DeepEqual(m, again) {
		t.Errorf("round trip changed the manifest:\n%s", text)
	}
}

func TestParseVolumeAndPort(t *testing.T) {
	if _, err := ParseVolume("./../x:/y"); err == nil {
		t.Error("escaping bind accepted")
	}
	if v, err := ParseVolume(".:/workspace"); err != nil || v.Source != "." {
		t.Errorf("project root bind parsed as %+v, %v", v, err)
	}
	if _, err := ParseVolume("data:relative"); err == nil {
		t.Error("relative container path accepted")
	}
	if p, err := ParsePort("8080:3000"); err != nil || p.String() != "8080:3000" {
		t.Errorf("port parsed as %+v, %v", p, err)
	}
	if _, err := ParsePort("0"); err == nil {
		t.Error("port 0 accepted")
	}
}

// TestMarshalCommentOnMissingField checks that a comment about a field that
// isn't set goes on the closest line that is, naming the field.
func TestMarshalCommentOnMissingField(t *testing.T) {
	m := &Manifest{Version: Version}
	m.Services = Services{{Name: "static", Build: &Build{Context: "static"}}}
	content, err := Marshal(m, MarshalOptions{Comments: map[string]string{"services.static.ports": "TODO(offload): no port is opened"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "static: # TODO(offload): ports: no port is opened") {
		t.Errorf("comment is missing:\n%s", content)
	}
}

func TestProcesses(t *testing.T) {
	content := `version: 1
services:
  dev:
    image: node:22-bookworm
    processes:
      web: cd apps/web && pnpm dev
      api: cd apps/api && PORT=4000 pnpm dev
`
	m, err := Parse([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
	dev := m.Services.Get("dev")
	if dev.Mode() != ModeScript || len(dev.Processes) != 2 || dev.Processes[0].Name != "web" || dev.Processes[1].Command != "cd apps/api && PORT=4000 pnpm dev" {
		t.Errorf("dev parsed as %+v", dev)
	}
	// Processes keep their order when written.
	written, err := Marshal(m, MarshalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(written), "    processes:\n      web: cd apps/web && pnpm dev\n      api: ") {
		t.Errorf("processes written as:\n%s", written)
	}

	expectProblem(t, problemsOf(t, "version: 1\nservices:\n  dev:\n    image: node:22\n    script: x\n    processes: {web: y}\n"),
		"services.dev.processes", `"script" or "processes", not both`, 0)
	expectProblem(t, problemsOf(t, "version: 1\nservices:\n  dev:\n    image: node:22\n    processes: {Web: y}\n"),
		"services.dev.processes.Web", "isn't a valid process name", 0)
	expectProblem(t, problemsOf(t, "version: 1\nservices:\n  dev:\n    image: node:22\n    processes: {web: \"\"}\n"),
		"services.dev.processes.web", "is empty", 0)
	expectProblem(t, problemsOf(t, "version: 1\nservices:\n  dev:\n    processes: {web: y}\n"),
		"services.dev.image", "needs an image", 0)
}

// TestAppSettings reads environments with variables, and processes with
// their own settings, and writes them back in their shortest form.
func TestAppSettings(t *testing.T) {
	content := `version: 1
environments:
  dev:
    env: {APP_ENV: dev}
  test:
services:
  dev:
    image: node:22
    resources: {cpus: 1.5, memory: 2g}
    processes:
      web:
        command: pnpm dev
        working_dir: apps/web
        env: {PORT: "3000"}
        ports: ["3000"]
        uses: {api: {API_URL: "http://localhost:4000"}}
        healthcheck: curl -fs localhost:3000
      api: pnpm start
`
	m, err := Parse([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Environments.Names(); !reflect.DeepEqual(got, []string{"dev", "test"}) || m.Environments[0].Env["APP_ENV"] != "dev" || m.Environments.Default() != "dev" {
		t.Errorf("environments %+v", m.Environments)
	}
	dev := m.Services.Get("dev")
	web := dev.Processes[0]
	if web.WorkingDir != "apps/web" || web.Env["PORT"] != "3000" || web.Uses["api"]["API_URL"] != "http://localhost:4000" ||
		web.Healthcheck.Test != "curl -fs localhost:3000" || dev.Resources.CPUs != 1.5 || dev.Resources.Memory != "2g" {
		t.Errorf("dev parsed as %+v, web as %+v", dev, web)
	}
	if ports := dev.ParsedPorts(); len(ports) != 1 || ports[0].Container != 3000 {
		t.Errorf("ports %v", ports)
	}

	written, err := Marshal(m, MarshalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"environments:\n  dev:\n    env:\n      APP_ENV: dev\n  test: {}\n", "      api: pnpm start\n", "        working_dir: apps/web\n"} {
		if !strings.Contains(string(written), want) {
			t.Errorf("missing %q in:\n%s", want, written)
		}
	}
	if again, err := Parse(written); err != nil || !reflect.DeepEqual(again.Services.Get("dev").Processes, dev.Processes) {
		t.Errorf("round trip: %v\n%s", err, written)
	}
	// Environments without settings stay a list.
	plain, _ := Parse([]byte("version: 1\nenvironments: [dev, test]\nservices: {a: {image: x}}\n"))
	if written, _ := Marshal(plain, MarshalOptions{}); !strings.Contains(string(written), "environments:\n  - dev\n  - test\n") {
		t.Errorf("written as:\n%s", written)
	}
}

func TestAppSettingsProblems(t *testing.T) {
	sandbox := "version: 1\nservices:\n  db: {image: postgres:17}\n  dev:\n    image: node:22\n    processes:\n"
	for _, test := range []struct{ name, content, path, text string }{
		{"unknown process field", sandbox + "      web: {command: x, port: 3000}\n", "", `unknown field "port"`},
		{"unknown use", sandbox + "      web: {command: x, uses: {apy: {A: b}}}\n", "services.dev.processes.web.uses.apy", `no service or process named "apy"`},
		{"uses itself", sandbox + "      web: {command: x, uses: {web: {A: b}}}\n", "services.dev.processes.web.uses.web", "can't use itself"},
		{"bad use variable", sandbox + "      web: {command: x, uses: {db: {\"A-B\": c}}}\n", "services.dev.processes.web.uses.db.A-B", "variable name"},
		{"shared container port", sandbox + "      web: {command: x, ports: [\"3000\"]}\n      api: {command: y, ports: [\"4000:3000\"]}\n", "services.dev.processes.api.ports[0]", "container port 3000 is listed twice"},
		{"shared local port", sandbox + "      web: {command: x, ports: [\"3000\"]}\n  other: {image: x, ports: [\"3000\"]}\n", "services.other.ports[0]", `also used by process "web"`},
		{"bad process port", sandbox + "      web: {command: x, ports: [\"web\"]}\n", "services.dev.processes.web.ports[0]", "isn't a port"},
		{"escaping working dir", sandbox + "      web: {command: x, working_dir: ../x}\n", "services.dev.processes.web.working_dir", "outside the project"},
		{"bad memory", "version: 1\nservices:\n  db: {image: x, resources: {memory: lots}}\n", "services.db.resources.memory", "memory size"},
		{"negative cpus", "version: 1\nservices:\n  db: {image: x, resources: {cpus: -1}}\n", "services.db.resources.cpus", "positive"},
		{"uses on an image", "version: 1\nservices:\n  db: {image: x}\n  web: {image: y, uses: {db: {A: b}}}\n", "services.web.uses", "only applies to script services"},
		{"bad environment variable", "version: 1\nenvironments: {dev: {env: {\"A B\": c}}}\nservices: {a: {image: x}}\n", "environments.dev.env.A B", "variable name"},
		{"unknown environment field", "version: 1\nenvironments: {dev: {vars: {}}}\nservices: {a: {image: x}}\n", "", `unknown field "vars"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			expectProblem(t, problemsOf(t, test.content), test.path, test.text, 0)
		})
	}
}
