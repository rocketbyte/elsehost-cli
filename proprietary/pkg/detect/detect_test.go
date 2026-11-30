// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/compose"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/stack"
)

// roundTrip writes a draft and parses it back, failing unless the result is
// a valid manifest.
func roundTrip(t *testing.T, draft *Draft) *manifest.Manifest {
	t.Helper()
	data, err := draft.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := manifest.Parse(data)
	if err != nil {
		t.Fatalf("draft isn't a valid manifest: %v\n%s", err, data)
	}
	return parsed
}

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
	if web.Command != "pnpm exec turbo run dev --filter=web --env-mode=loose -- -H 0.0.0.0" || web.WorkingDir != "." || web.Port != 3001 {
		t.Errorf("web = %+v", web)
	}
	docs := app(t, report, "docs")
	if docs.Command != "pnpm exec turbo run dev --filter=docs --env-mode=loose -- --host 0.0.0.0" || docs.Port != 5173 {
		t.Errorf("docs = %+v", docs)
	}
	if len(report.Services) != 1 || report.Services[0].Kind != "postgres" || !containsString(web.Uses, "postgres") || len(docs.Uses) != 0 {
		t.Errorf("services = %+v, web uses %v, docs uses %v", report.Services, web.Uses, docs.Uses)
	}

	draft := report.Draft(DraftOptions{SeparateServices: true})
	m := draft.Manifest
	install := m.Services.Get("install")
	if install == nil || !install.Once || install.Install != "pnpm install" {
		t.Fatalf("install service = %+v", install)
	}
	webService := m.Services.Get("web")
	if webService.Install != "" || !containsString(webService.DependsOn, "install") || !containsString(webService.DependsOn, "postgres") {
		t.Errorf("web service = %+v", webService)
	}
	if webService.Env["DATABASE_URL"] != "postgres://app:app@postgres:5432/app" || webService.Ports[0] != "3001" {
		t.Errorf("web service = %+v", webService)
	}
	if postgres := m.Services.Get("postgres"); postgres.Healthcheck == nil || postgres.Image != "postgres:17" {
		t.Errorf("postgres service = %+v", postgres)
	}

	// The draft must be a valid manifest that runs with loopback ports.
	parsed := roundTrip(t, draft)
	files, err := stack.Build(parsed, stack.Options{ProjectName: "mono"})
	if err != nil {
		t.Fatal(err)
	}
	project, err := compose.Parse(files.Compose, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	var published []uint16
	for _, service := range project.Services {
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
	// Its debugger is off: nothing outside the container could reach it.
	if api.Command != "npx --no-install nx run api:serve --inspect=false" || api.Confidence != ConfidenceLow {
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
	// Credentials survive writing and reading the manifest literally.
	parsed := roundTrip(t, report.Draft(DraftOptions{SeparateServices: true}))
	if db := parsed.Services.Get("postgres"); db.Env["POSTGRES_PASSWORD"] != "s3cr$t" || db.Env["POSTGRES_DB"] != "shop_dev" {
		t.Errorf("postgres env = %v", db.Env)
	}
	if web := parsed.Services.Get("my-project"); web.Env["DATABASE_URL"] != service.overrides["DATABASE_URL"] {
		t.Errorf("web env = %v", web.Env)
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
	draft := mustRun(t, root).Draft(DraftOptions{SeparateServices: true})
	a, b := draft.Manifest.Services.Get("a"), draft.Manifest.Services.Get("b")
	if a.Ports[0] != "5173" || b.Ports[0] != "5174:5173" || len(draft.Notes) != 1 || draft.Guesses["services.b.ports"] == "" {
		t.Errorf("ports = %v, %v; notes = %v; guesses = %v", a.Ports, b.Ports, draft.Notes, draft.Guesses)
	}

	// Ports in use elsewhere are skipped too.
	busy := mustRun(t, root).Draft(DraftOptions{SeparateServices: true, PortInUse: func(port int) bool { return port == 5173 }})
	if got := busy.Manifest.Services.Get("a").Ports[0]; got != "5174:5173" {
		t.Errorf("a opens at %s", got)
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
	built := report.Draft(DraftOptions{SeparateServices: true}).Manifest.Services.Get("service")
	if built.Mode() != manifest.ModeBuild || built.Build.Context != "service" || built.Ports[0] != "80" {
		t.Errorf("service = %+v", built)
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
