// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/compose"
)

// writeTree creates files in a temporary project directory.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "my-project")
	for name, content := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

// mustRun runs detection and fails the test on error.
func mustRun(t *testing.T, root string) *Report {
	t.Helper()
	report, err := Run(root)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

// app returns the named app from a report.
func app(t *testing.T, report *Report, name string) App {
	t.Helper()
	for _, candidate := range report.Apps {
		if candidate.Name == name {
			return candidate
		}
	}
	var names []string
	for _, candidate := range report.Apps {
		names = append(names, candidate.Name)
	}
	t.Fatalf("no app %q (apps: %v); steps: %+v", name, names, report.Steps)
	return App{}
}

func TestNextJSWithPnpm(t *testing.T) {
	root := writeTree(t, map[string]string{
		"package.json":   `{"name":"shop","scripts":{"dev":"next dev","build":"next build"},"dependencies":{"next":"15.0.0","react":"19.0.0"}}`,
		"pnpm-lock.yaml": "lockfileVersion: '9.0'\n",
		".nvmrc":         "v20.11.0\n",
	})
	report := mustRun(t, root)
	web := app(t, report, "shop")
	if web.Framework != "next" || web.Image != "node:20-bookworm" || web.Port != 3000 {
		t.Errorf("unexpected app: %+v", web)
	}
	if web.Command != "pnpm run dev -H 0.0.0.0" {
		t.Errorf("command = %q", web.Command)
	}
	if web.Install != "pnpm install" || web.InstallDir != "." {
		t.Errorf("install = %q in %q", web.Install, web.InstallDir)
	}
	if web.Env["HOSTNAME"] != "0.0.0.0" || web.Env["PORT"] != "3000" {
		t.Errorf("env = %v", web.Env)
	}
}

func TestViteWithExplicitPort(t *testing.T) {
	root := writeTree(t, map[string]string{
		"package.json": `{"scripts":{"dev":"vite --port 4000"},"devDependencies":{"vite":"6.0.0"},"engines":{"node":">=18"}}`,
	})
	web := app(t, mustRun(t, root), "my-project")
	if web.Port != 4000 || web.Command != "npm run dev -- --host 0.0.0.0" || web.Version != "22" {
		t.Errorf("unexpected app: %+v", web)
	}
	if web.Confidence != ConfidenceHigh {
		t.Errorf("confidence = %s", web.Confidence)
	}
}

func TestComplexScriptIsLowConfidence(t *testing.T) {
	root := writeTree(t, map[string]string{
		"package.json": `{"scripts":{"dev":"concurrently \"vite\" \"tsc -w\""},"devDependencies":{"vite":"6.0.0"}}`,
	})
	web := app(t, mustRun(t, root), "my-project")
	if web.Command != "npm run dev" || web.Confidence != ConfidenceLow {
		t.Errorf("unexpected app: %+v", web)
	}
}

func TestUnsupportedAppsAreSkipped(t *testing.T) {
	root := writeTree(t, map[string]string{
		"package.json": `{"scripts":{"dev":"electron ."},"devDependencies":{"electron":"30.0.0"}}`,
	})
	report := mustRun(t, root)
	if len(report.Apps) != 0 {
		t.Errorf("expected no apps, got %+v", report.Apps)
	}
}

func TestTurborepo(t *testing.T) {
	root := writeTree(t, map[string]string{
		"package.json":        `{"name":"mono","private":true,"devDependencies":{"turbo":"2.0.0"},"packageManager":"pnpm@9.12.0"}`,
		"pnpm-workspace.yaml": "packages:\n  - 'apps/*'\n  - 'packages/*'\n",
		"turbo.json":          `{"tasks":{"dev":{"persistent":true}}}`,
		"apps/web/package.json": `{"name":"web","scripts":{"dev":"next dev --port 3001"},
			"dependencies":{"next":"15.0.0","@prisma/client":"5.0.0"}}`,
		"apps/web/prisma/schema.prisma": "datasource db {\n  provider = \"postgresql\"\n  url = env(\"DATABASE_URL\")\n}\n",
		"apps/docs/package.json":        `{"name":"docs","scripts":{"dev":"vite"},"devDependencies":{"vite":"6.0.0"}}`,
		"packages/ui/package.json":      `{"name":"@mono/ui","scripts":{"dev":"tsup --watch"}}`,
	})
	report := mustRun(t, root)
	if report.Workspace == nil || report.Workspace.Tool != "turborepo" || report.Workspace.PackageManager != "pnpm" {
		t.Fatalf("workspace = %+v", report.Workspace)
	}
	if len(report.Apps) != 2 {
		t.Fatalf("apps = %+v", report.Apps)
	}
	web := app(t, report, "web")
	if web.Command != "pnpm exec turbo run dev --filter=web -- -H 0.0.0.0" || web.WorkingDir != "." || web.Port != 3001 {
		t.Errorf("web = %+v", web)
	}
	docs := app(t, report, "docs")
	if docs.Command != "pnpm exec turbo run dev --filter=docs -- --host 0.0.0.0" || docs.Port != 5173 {
		t.Errorf("docs = %+v", docs)
	}
	if len(report.Services) != 1 || report.Services[0].Kind != "postgres" || !containsString(web.Uses, "postgres") || len(docs.Uses) != 0 {
		t.Errorf("services = %+v, web uses %v, docs uses %v", report.Services, web.Uses, docs.Uses)
	}

	generated, err := Generate(report, GenerateOptions{ProjectName: "mono"})
	if err != nil {
		t.Fatal(err)
	}
	text := string(generated.Compose)
	for _, expected := range []string{
		"install:", "service_completed_successfully", "service_healthy", "127.0.0.1:3001:3001", "127.0.0.1:5173:5173",
		"DATABASE_URL: postgres://app:app@postgres:5432/app", "no-new-privileges:true", "..:/workspace", GeneratedMarker,
	} {
		if !strings.Contains(text, expected) {
			t.Errorf("compose file doesn't contain %q:\n%s", expected, text)
		}
	}
	if strings.Count(text, "OFFLOAD_INSTALL:") != 1 {
		t.Errorf("only the install service should install:\n%s", text)
	}
	if !IsGenerated(generated.Compose) {
		t.Error("generated compose file isn't marked as generated")
	}

	// The generated file must be valid for the Compose parser that plans
	// forwards.
	parsed, err := compose.Parse(generated.Compose, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	var published []uint16
	for _, service := range parsed.Services {
		for _, port := range service.Ports {
			if port.HostIP != "127.0.0.1" {
				t.Errorf("service %s publishes on %q", service.Name, port.HostIP)
			}
			published = append(published, port.Published)
		}
	}
	if len(published) != 2 {
		t.Errorf("published ports = %v", published)
	}
}

func TestNx(t *testing.T) {
	root := writeTree(t, map[string]string{
		"package.json":      `{"name":"acme","devDependencies":{"nx":"20.0.0"}}`,
		"package-lock.json": "{}",
		"nx.json":           `{}`,
		"apps/api/project.json": `{"name":"api","projectType":"application",
			"targets":{"serve":{"executor":"@nx/js:node","options":{"buildTarget":"api:build"}}}}`,
		"apps/shop/project.json": `{"name":"shop","projectType":"application",
			"targets":{"serve":{"executor":"@nx/next:server","options":{"port":4300}}}}`,
		"libs/ui/project.json": `{"name":"ui","projectType":"library"}`,
	})
	report := mustRun(t, root)
	if report.Workspace == nil || report.Workspace.Tool != "nx" {
		t.Fatalf("workspace = %+v", report.Workspace)
	}
	shop := app(t, report, "shop")
	if shop.Command != "npx --no-install nx run shop:serve --hostname=0.0.0.0" || shop.Port != 4300 || shop.WorkingDir != "." {
		t.Errorf("shop = %+v", shop)
	}
	api := app(t, report, "api")
	if api.Command != "npx --no-install nx run api:serve" || api.Confidence != ConfidenceLow {
		t.Errorf("api = %+v", api)
	}
	if len(report.Apps) != 2 {
		t.Errorf("apps = %+v", report.Apps)
	}
}

func TestDjangoWithLocalDatabase(t *testing.T) {
	root := writeTree(t, map[string]string{
		"manage.py":        "#!/usr/bin/env python\n",
		"requirements.txt": "Django==5.1\npsycopg[binary]>=3.2\n",
		".python-version":  "3.12.4\n",
		".env":             "DATABASE_URL=postgres://shop:s3cr$t@localhost:5432/shop_dev?sslmode=disable\n",
	})
	report := mustRun(t, root)
	web := app(t, report, "my-project")
	if web.Framework != "django" || web.Image != "python:3.12-bookworm" || web.Command != ".venv/bin/python manage.py runserver 0.0.0.0:8000" {
		t.Errorf("app = %+v", web)
	}
	if len(report.Services) != 1 {
		t.Fatalf("services = %+v", report.Services)
	}
	service := report.Services[0]
	if service.credentials.user != "shop" || service.credentials.password != "s3cr$t" || service.credentials.database != "shop_dev" {
		t.Errorf("credentials = %+v", service.credentials)
	}
	if url := service.overrides["DATABASE_URL"]; url != "postgres://shop:s3cr$t@postgres:5432/shop_dev?sslmode=disable" {
		t.Errorf("DATABASE_URL = %q", url)
	}
	generated, err := Generate(report, GenerateOptions{ProjectName: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	// Dollar signs must be escaped so that Compose doesn't interpolate them.
	if !strings.Contains(string(generated.Compose), "s3cr$$t") || strings.Contains(string(generated.Compose), "s3cr$t") {
		t.Errorf("dollar signs aren't escaped:\n%s", generated.Compose)
	}
}

func TestHostedDatabaseIsNotStarted(t *testing.T) {
	root := writeTree(t, map[string]string{
		"package.json": `{"scripts":{"start":"node server.js"},"dependencies":{"express":"4.0.0","pg":"8.0.0"}}`,
		".env":         "DATABASE_URL=postgres://u:p@db.example.com:5432/prod\n",
	})
	report := mustRun(t, root)
	if len(report.Services) != 0 {
		t.Errorf("services = %+v", report.Services)
	}
	server := app(t, report, "my-project")
	if server.Framework != "express" || server.Confidence != ConfidenceLow || server.Command != "npm run start" {
		t.Errorf("app = %+v", server)
	}
}

func TestFrontendAndBackendFolders(t *testing.T) {
	root := writeTree(t, map[string]string{
		"frontend/package.json":       `{"name":"frontend","scripts":{"dev":"vite"},"devDependencies":{"vite":"6.0.0"}}`,
		"frontend/yarn.lock":          "",
		"backend/requirements.txt":    "fastapi\nuvicorn[standard]\nredis>=5\n",
		"backend/app/main.py":         "from fastapi import FastAPI\n\napp = FastAPI()\n",
		"backend/uv.lock":             "",
		"backend/pyproject.toml":      "[project]\nname = \"backend\"\nrequires-python = \">=3.11\"\n",
		"node_modules/x/package.json": `{"scripts":{"dev":"vite"}}`,
	})
	report := mustRun(t, root)
	if len(report.Apps) != 2 {
		t.Fatalf("apps = %+v", report.Apps)
	}
	frontend := app(t, report, "frontend")
	if frontend.Command != "yarn run dev --host 0.0.0.0" || frontend.InstallDir != "frontend" {
		t.Errorf("frontend = %+v", frontend)
	}
	backend := app(t, report, "backend")
	if backend.Command != "python -m uv run uvicorn app.main:app --host 0.0.0.0 --port 8000 --reload" || backend.Version != "3.13" {
		t.Errorf("backend = %+v", backend)
	}
	if len(report.Services) != 1 || report.Services[0].Kind != "redis" || !containsString(backend.Uses, "redis") || len(frontend.Uses) != 0 {
		t.Errorf("services = %+v", report.Services)
	}
	if got := backend.dependencies["uvicorn"]; !got {
		t.Errorf("dependencies = %v", backend.dependencies)
	}
}

func TestPortConflictsGetDistinctPorts(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a/package.json": `{"scripts":{"dev":"vite"},"devDependencies":{"vite":"6"}}`,
		"b/package.json": `{"scripts":{"dev":"vite"},"devDependencies":{"vite":"6"}}`,
	})
	report := mustRun(t, root)
	generated, err := Generate(report, GenerateOptions{ProjectName: "two"})
	if err != nil {
		t.Fatal(err)
	}
	if generated.Ports["a"] != 5173 || generated.Ports["b"] != 5174 || len(generated.Notes) != 1 {
		t.Errorf("ports = %v, notes = %v", generated.Ports, generated.Notes)
	}
}

func TestGoRubyRust(t *testing.T) {
	root := writeTree(t, map[string]string{
		"api/go.mod":             "module example.com/api\n\ngo 1.23.4\n\nrequire github.com/jackc/pgx/v5 v5.7.0\n",
		"api/cmd/server/main.go": "package main\n",
		"web/Gemfile":            "source 'https://rubygems.org'\ngem 'rails', '~> 8.0'\ngem 'redis'\n",
		"web/.ruby-version":      "3.3.6\n",
		"worker/Cargo.toml":      "[package]\nname = \"worker\"\n\n[dependencies]\nsqlx = { version = \"0.8\", features = [\"postgres\"] }\n",
		"worker/src/main.rs":     "fn main() {}\n",
	})
	report := mustRun(t, root)
	api := app(t, report, "api")
	if api.Image != "golang:1.23-bookworm" || api.Command != "go run ./cmd/server" {
		t.Errorf("api = %+v", api)
	}
	web := app(t, report, "web")
	if web.Framework != "rails" || web.Image != "ruby:3.3-bookworm" || web.Command != "bin/rails server -b 0.0.0.0 -p 3000" {
		t.Errorf("web = %+v", web)
	}
	worker := app(t, report, "worker")
	if worker.Command != "cargo run" || !containsString(worker.Ignores, "/worker/target") {
		t.Errorf("worker = %+v", worker)
	}
	kinds := map[string]bool{}
	for _, service := range report.Services {
		kinds[service.Kind] = true
	}
	if !kinds["postgres"] || !kinds["redis"] || len(kinds) != 2 {
		t.Errorf("services = %+v", report.Services)
	}
}

func TestDockerfileFallbackAndDevcontainer(t *testing.T) {
	root := writeTree(t, map[string]string{
		"service/Dockerfile": "FROM nginx:1.27\nEXPOSE 80\n",
	})
	report := mustRun(t, root)
	service := app(t, report, "service")
	if service.Dockerfile != "service/Dockerfile" || service.Port != 80 {
		t.Errorf("service = %+v", service)
	}
	generated, err := Generate(report, GenerateOptions{ProjectName: "svc"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(generated.Compose), "context: ../service") {
		t.Errorf("compose:\n%s", generated.Compose)
	}

	root = writeTree(t, map[string]string{
		"package.json": `{"scripts":{"dev":"vite"},"devDependencies":{"vite":"6"}}`,
		".devcontainer/devcontainer.json": `{
			// Comments are allowed in dev container files.
			"image": "mcr.microsoft.com/devcontainers/typescript-node:22",
			"forwardPorts": [5174],
			"postCreateCommand": "npm ci",
		}`,
	})
	web := app(t, mustRun(t, root), "my-project")
	if web.Image != "mcr.microsoft.com/devcontainers/typescript-node:22" || web.Port != 5174 || web.Install != "npm ci" {
		t.Errorf("web = %+v", web)
	}
}

func TestSymlinksOutsideTheProjectAreIgnored(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret.json")
	if err := os.WriteFile(outside, []byte(`{"scripts":{"dev":"vite"},"devDependencies":{"vite":"6"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	root := writeTree(t, map[string]string{"README.md": "hi"})
	if err := os.Symlink(outside, filepath.Join(root, "package.json")); err != nil {
		t.Skip("symbolic links aren't supported:", err)
	}
	if report := mustRun(t, root); len(report.Apps) != 0 {
		t.Errorf("followed a symbolic link out of the project: %+v", report.Apps)
	}
}

func TestConfig(t *testing.T) {
	root := writeTree(t, map[string]string{
		"frontend/package.json":    `{"scripts":{"dev":"vite"},"devDependencies":{"vite":"6"}}`,
		"backend/requirements.txt": "flask\npsycopg2-binary\n",
		"backend/app.py":           "from flask import Flask\napp = Flask(__name__)\n",
	})
	config, err := ParseConfig([]byte(`
version: 1
apps:
  frontend:
    port: 5500
    env:
      VITE_API: http://localhost:5000
  backend:
    command: .venv/bin/flask --app app run --host 0.0.0.0 --port 5000
  worker:
    path: backend
    image: python:3.13-bookworm
    command: .venv/bin/python worker.py
    uses: [postgres]
services:
  postgres:
    localPort: 15432
  cache:
    kind: redis
ignore:
  - /backend/uploads
`))
	if err != nil {
		t.Fatal(err)
	}
	report := mustRun(t, root)
	if err := report.Apply(config); err != nil {
		t.Fatal(err)
	}
	if len(report.Apps) != 3 || len(report.Services) != 2 {
		t.Fatalf("apps = %+v, services = %+v", report.Apps, report.Services)
	}
	frontend := app(t, report, "frontend")
	if frontend.Port != 5500 || frontend.Env["PORT"] != "5500" || frontend.Env["VITE_API"] != "http://localhost:5000" {
		t.Errorf("frontend = %+v", frontend)
	}
	worker := app(t, report, "worker")
	if worker.Path != "backend" || worker.WorkingDir != "backend" || !containsString(worker.Uses, "postgres") {
		t.Errorf("worker = %+v", worker)
	}
	generated, err := Generate(report, GenerateOptions{ProjectName: "cfg"})
	if err != nil {
		t.Fatal(err)
	}
	text := string(generated.Compose)
	if !strings.Contains(text, "127.0.0.1:15432:5432") {
		t.Errorf("compose:\n%s", text)
	}
	if !containsString(generated.Ignores, "/backend/uploads") || !containsString(generated.Ignores, "/.offload/home") {
		t.Errorf("ignores = %v", generated.Ignores)
	}

	// Turning things off.
	off := false
	report = mustRun(t, root)
	if err := report.Apply(&Config{Version: 1, Apps: map[string]AppConfig{"backend": {Enabled: &off}}, Services: map[string]ServiceConfig{"postgres": {Enabled: &off}}}); err != nil {
		t.Fatal(err)
	}
	if len(report.Apps) != 1 || len(report.Services) != 0 {
		t.Errorf("apps = %+v, services = %+v", report.Apps, report.Services)
	}

	// Only listed apps.
	report = mustRun(t, root)
	if err := report.Apply(&Config{Version: 1, Detect: &off, Apps: map[string]AppConfig{"frontend": {}}}); err != nil {
		t.Fatal(err)
	}
	if len(report.Apps) != 1 || report.Apps[0].Name != "frontend" {
		t.Errorf("apps = %+v", report.Apps)
	}
}

func TestConfigErrors(t *testing.T) {
	for name, content := range map[string]string{
		"unknown field":  "version: 1\napps:\n  web:\n    comand: npm start\n",
		"escaping path":  "version: 1\napps:\n  web:\n    path: ../other\n",
		"absolute path":  "version: 1\napps:\n  web:\n    path: /etc\n",
		"bad name":       "version: 1\napps:\n  Web App:\n    command: x\n",
		"bad image":      "version: 1\napps:\n  web:\n    image: 'node; rm -rf /'\n",
		"bad port":       "version: 1\napps:\n  web:\n    port: 70000\n",
		"bad env":        "version: 1\napps:\n  web:\n    env:\n      'A-B': x\n",
		"bad kind":       "version: 1\nservices:\n  db:\n    kind: oracle\n",
		"future version": "version: 2\n",
		"bad source":     "version: 1\nsource: magic\n",
		"reserved name":  "version: 1\napps:\n  install:\n    command: x\n",
	} {
		if _, err := ParseConfig([]byte(content)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if config, err := ParseConfig(nil); err != nil || config.Version != 1 {
		t.Errorf("empty config: %v, %+v", err, config)
	}
}

func TestConfigRoundTrip(t *testing.T) {
	root := writeTree(t, map[string]string{
		"package.json": `{"scripts":{"dev":"next dev"},"dependencies":{"next":"15","pg":"8"}}`,
	})
	report := mustRun(t, root)
	data, err := ConfigFromReport(report).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	config, err := ParseConfig(data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	again := mustRun(t, root)
	if err := again.Apply(config); err != nil {
		t.Fatal(err)
	}
	if len(again.Apps) != 1 || again.Apps[0].Command != report.Apps[0].Command || len(again.Services) != 1 {
		t.Errorf("round trip changed the result: %+v", again.Apps)
	}
}

func TestServiceName(t *testing.T) {
	for input, expected := range map[string]string{
		"@acme/Web App": "acme-web-app",
		"my_api":        "my_api",
		"--x--":         "x",
		"日本":            "",
	} {
		if actual := ServiceName(input); actual != expected {
			t.Errorf("ServiceName(%q) = %q, want %q", input, actual, expected)
		}
	}
}

func TestStripJSONComments(t *testing.T) {
	input := `{"a": "http://x", /* block */ "b": [1, 2,], // line
	}`
	if actual := string(stripJSONComments([]byte(input))); strings.Contains(actual, "block") || strings.Contains(actual, ",]") ||
		!strings.Contains(actual, "http://x") {
		t.Errorf("stripJSONComments = %q", actual)
	}
}

func TestParseDotEnv(t *testing.T) {
	values := parseDotEnv("# comment\nexport A=1\nB=\"two words\" \nC='x#y'\nD=plain # trailing\nbad line\n")
	if values["A"] != "1" || values["B"] != "two words" || values["C"] != "x#y" || values["D"] != "plain" || len(values) != 4 {
		t.Errorf("parseDotEnv = %v", values)
	}
}
