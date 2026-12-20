// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

// TestWorkspaceSandbox checks that a workspace's apps run in one sandbox
// that installs once, builds the libraries they import, and runs each app as
// a process with its own folder and port.
func TestWorkspaceSandbox(t *testing.T) {
	root := writeTree(t, map[string]string{
		"package.json":        `{"name": "shop", "private": true, "packageManager": "pnpm@10.0.0"}`,
		"pnpm-workspace.yaml": "packages:\n  - apps/*\n  - packages/*\n",
		"pnpm-lock.yaml":      "lockfileVersion: '9.0'\n",
		"apps/api/package.json": `{"name": "api", "scripts": {"dev": "tsx watch src/main.ts"},
			"dependencies": {"@shop/core": "workspace:*", "fastify": "5.0.0", "pg": "8.0.0"}}`,
		"apps/worker/package.json": `{"name": "worker", "scripts": {"dev": "PORT=8081 tsx watch src/main.ts"},
			"dependencies": {"@shop/core": "workspace:*", "fastify": "5.0.0"}}`,
		"packages/core/package.json":  `{"name": "@shop/core", "main": "dist/index.js"}`,
		"packages/core/tsconfig.json": `{}`,
	})
	draft := mustRun(t, root).Draft(DraftOptions{})
	m := roundTrip(t, draft)

	if names := serviceNames(m); !reflect.DeepEqual(names, []string{"dev", "postgres"}) {
		t.Fatalf("services = %v, want a sandbox and the database", names)
	}
	dev := m.Services.Get("dev")
	if dev.Install != "pnpm install" || !reflect.DeepEqual(dev.Before, []string{"pnpm exec tsc -b packages/core"}) || dev.WorkingDir != "" {
		t.Errorf("dev installs with %q, before %q, in %q", dev.Install, dev.Before, dev.WorkingDir)
	}
	// Each app's folder, variables, and ports are its own settings.
	want := manifest.Processes{
		{Name: "api", Command: "pnpm run dev", WorkingDir: "apps/api", Env: map[string]string{"PORT": "3000"}, Ports: []string{"3000"}},
		{Name: "worker", Command: "pnpm run dev", WorkingDir: "apps/worker", Env: map[string]string{"PORT": "8081"}, Ports: []string{"8081"}},
	}
	for i := range dev.Processes {
		dev.Processes[i].Environments = nil
	}
	if !reflect.DeepEqual(dev.Processes, want) {
		t.Errorf("processes = %+v, want %+v", dev.Processes, want)
	}
	if len(dev.Ports) != 0 || !reflect.DeepEqual(dev.DependsOn, []string{"postgres"}) {
		t.Errorf("ports %v, depends on %v", dev.Ports, dev.DependsOn)
	}
	if dev.Env["HOST"] != "0.0.0.0" || dev.Env["PORT"] != "" || !strings.Contains(dev.Env["DATABASE_URL"], "@postgres:5432/") {
		t.Errorf("env = %v", dev.Env)
	}

	// Guesses follow the apps into the sandbox, so their comments land on
	// the right lines.
	if reason := draft.Guesses["services.dev.processes.api.ports[0]"]; !strings.HasPrefix(reason, "port 3000 is a guess") {
		t.Errorf("port guess = %q (guesses %v)", reason, draft.Guesses)
	}
	if draft.Guesses["services.dev.before"] == "" {
		t.Error("the library build isn't marked as a guess")
	}
	content, err := draft.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), `- "3000" # TODO(elsehost): port 3000 is a guess`) {
		t.Errorf("the port guess isn't on its line:\n%s", content)
	}
}

// TestFoldersSandbox checks apps in separate folders with their own installs.
func TestFoldersSandbox(t *testing.T) {
	root := writeTree(t, map[string]string{
		"frontend/package.json":      `{"name": "frontend", "scripts": {"dev": "vite"}, "devDependencies": {"vite": "6.0.0"}}`,
		"frontend/package-lock.json": `{}`,
		"frontend/.nvmrc":            "22\n",
		"admin/package.json":         `{"name": "admin", "scripts": {"dev": "vite --port 5174"}, "devDependencies": {"vite": "6.0.0"}}`,
		"admin/package-lock.json":    `{}`,
		"admin/.nvmrc":               "24\n",
	})
	draft := mustRun(t, root).Draft(DraftOptions{})
	m := roundTrip(t, draft)
	dev := m.Services.Get("dev")
	if dev == nil || len(m.Services) != 1 {
		t.Fatalf("services = %v", serviceNames(m))
	}
	if dev.Install != "(cd admin && npm install --no-audit --no-fund) && (cd frontend && npm install --no-audit --no-fund)" ||
		!reflect.DeepEqual(dev.InstallWatch, []string{"admin/package.json", "admin/package-lock.json", "frontend/package.json", "frontend/package-lock.json"}) {
		t.Errorf("install %q watching %v", dev.Install, dev.InstallWatch)
	}
	// The newest Node.js runs both, and that's marked for checking.
	if dev.Image != "node:24-bookworm" || draft.Guesses["services.dev.image"] == "" {
		t.Errorf("image %q, guesses %v", dev.Image, draft.Guesses)
	}
}

// TestMixedToolchains checks that apps with different toolchains each keep
// their own service, and that a Dockerfile app stays separate.
func TestMixedToolchains(t *testing.T) {
	root := writeTree(t, map[string]string{
		"web/package.json":     `{"name": "web", "scripts": {"dev": "vite"}, "devDependencies": {"vite": "6.0.0"}}`,
		"api/requirements.txt": "fastapi\nuvicorn\n",
		"api/main.py":          "from fastapi import FastAPI\napp = FastAPI()\n",
		"worker/Dockerfile":    "FROM alpine\nEXPOSE 9000\n",
	})
	m := roundTrip(t, mustRun(t, root).Draft(DraftOptions{}))
	if names := serviceNames(m); !reflect.DeepEqual(names, []string{"api", "web", "worker"}) {
		t.Errorf("services = %v", names)
	}
}

// serviceNames lists a manifest's services in order.
func serviceNames(m *manifest.Manifest) []string {
	names := make([]string, len(m.Services))
	for i, service := range m.Services {
		names[i] = service.Name
	}
	return names
}

// turboTree is a Turborepo workspace whose apps import a built library.
func turboTree(turbo string) map[string]string {
	return map[string]string{
		"package.json":        `{"name":"mono","private":true,"devDependencies":{"turbo":"2.0.0"},"packageManager":"pnpm@9.12.0"}`,
		"pnpm-workspace.yaml": "packages:\n  - 'apps/*'\n  - 'packages/*'\n",
		"turbo.json":          turbo,
		"apps/web/package.json": `{"name":"web","scripts":{"dev":"vite"},
			"dependencies":{"@mono/ui":"workspace:*"},"devDependencies":{"vite":"6.0.0"}}`,
		"apps/api/package.json":    `{"name":"@mono/api","scripts":{"dev":"tsx watch src/main.ts"},"dependencies":{"@mono/ui":"workspace:*","express":"5.0.0"}}`,
		"packages/ui/package.json": `{"name":"@mono/ui","main":"dist/index.js","scripts":{"build":"tsc"}}`,
	}
}

// TestTurborepoSandboxBuildsLibrariesOnce checks that the tasks that apps'
// dev tasks depend on run once, before the apps start, instead of in every
// app's own Turborepo run at the same time.
func TestTurborepoSandboxBuildsLibrariesOnce(t *testing.T) {
	draft := mustRun(t, writeTree(t, turboTree(
		`{"tasks":{"build":{"dependsOn":["^build"],"outputs":["dist/**"]},"codegen":{},"dev":{"dependsOn":["^build","codegen"],"persistent":true}}}`,
	))).Draft(DraftOptions{})
	dev := roundTrip(t, draft).Services.Get("dev")
	if dev == nil {
		t.Fatalf("no sandbox in %v", draft.Manifest.Services)
	}
	want := []string{
		"pnpm exec turbo run build --filter='@mono/api^...' --filter='web^...' --env-mode=loose",
		"pnpm exec turbo run codegen --filter=@mono/api --filter=web --env-mode=loose",
	}
	if !reflect.DeepEqual(dev.Before, want) {
		t.Errorf("before = %q, want %q", dev.Before, want)
	}
	for _, process := range dev.Processes {
		if !strings.Contains(process.Command, " turbo run dev --only --filter=") {
			t.Errorf("%s runs %q, which builds its dependencies again", process.Name, process.Command)
		}
	}
	if !strings.Contains(draft.Guesses["services.dev.before"], "once, before they start") {
		t.Errorf("guesses = %v", draft.Guesses)
	}
}

// TestTurborepoSandboxKeepsLongRunningDependencies checks that a dev task
// that depends on another long-running task (such as a library's watch
// mode) keeps running it.
func TestTurborepoSandboxKeepsLongRunningDependencies(t *testing.T) {
	draft := mustRun(t, writeTree(t, turboTree(
		`{"tasks":{"dev":{"dependsOn":["^dev"],"persistent":true}}}`,
	))).Draft(DraftOptions{})
	dev := roundTrip(t, draft).Services.Get("dev")
	if len(dev.Before) != 0 || strings.Contains(fmt.Sprint(dev.Processes), "--only") {
		t.Errorf("before %q, processes %v", dev.Before, dev.Processes)
	}
	if !strings.Contains(draft.Guesses["services.dev.processes.web"], "can't run ahead of it") {
		t.Errorf("guesses = %v", draft.Guesses)
	}
}

// TestNxSandboxBuildsDependenciesOnce checks the same for Nx, with
// dependencies from nx.json's targetDefaults.
func TestNxSandboxBuildsDependenciesOnce(t *testing.T) {
	draft := mustRun(t, writeTree(t, map[string]string{
		"package.json":      `{"name":"acme","devDependencies":{"nx":"20.0.0"}}`,
		"package-lock.json": "{}",
		"nx.json":           `{"targetDefaults":{"serve":{"dependsOn":["^build"]},"build":{"dependsOn":["^build"]}}}`,
		"apps/api/project.json": `{"name":"api","projectType":"application",
			"targets":{"serve":{"executor":"@nx/js:node","options":{"buildTarget":"api:build"}}}}`,
		"apps/admin/project.json": `{"name":"admin","projectType":"application",
			"targets":{"serve":{"executor":"@nx/js:node","dependsOn":[{"target":"build","dependencies":true},"codegen"]}}}`,
	})).Draft(DraftOptions{})
	dev := roundTrip(t, draft).Services.Get("dev")
	if dev == nil {
		t.Fatalf("no sandbox in %v", draft.Manifest.Services)
	}
	if want := []string{"npx --no-install nx run-many -t build,codegen -p admin,api"}; !reflect.DeepEqual(dev.Before, want) {
		t.Errorf("before = %q, want %q", dev.Before, want)
	}
	for _, process := range dev.Processes {
		if !strings.Contains(process.Command, ":serve --excludeTaskDependencies") {
			t.Errorf("%s runs %q", process.Name, process.Command)
		}
	}
}

// TestSandboxPrefersTheWorkspaceVersion checks that when apps ask for
// different Node.js versions, the one the workspace root declares wins over
// the newest.
func TestSandboxPrefersTheWorkspaceVersion(t *testing.T) {
	draft := mustRun(t, writeTree(t, map[string]string{
		"package.json":          `{"name":"shop","private":true,"packageManager":"pnpm@10.0.0"}`,
		"pnpm-workspace.yaml":   "packages:\n  - apps/*\n",
		".nvmrc":                "22\n",
		"apps/web/package.json": `{"name":"web","scripts":{"dev":"vite"},"devDependencies":{"vite":"6.0.0"}}`,
		"apps/api/package.json": `{"name":"api","scripts":{"dev":"tsx watch main.ts"},"dependencies":{"express":"5.0.0"}}`,
		"apps/api/.nvmrc":       "24\n",
	})).Draft(DraftOptions{})
	dev := roundTrip(t, draft).Services.Get("dev")
	if dev == nil || dev.Image != "node:22-bookworm" || !strings.Contains(draft.Guesses["services.dev.image"], "Node.js 22, from .nvmrc") {
		t.Errorf("image %v, guesses %v", dev, draft.Guesses)
	}
}
