// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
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
	want := manifest.Processes{
		{Name: "api", Command: "cd apps/api && export PORT=3000 && pnpm run dev"},
		{Name: "worker", Command: "cd apps/worker && export PORT=8081 && pnpm run dev"},
	}
	if !reflect.DeepEqual(dev.Processes, want) {
		t.Errorf("processes = %+v, want %+v", dev.Processes, want)
	}
	if !reflect.DeepEqual(dev.Ports, []string{"3000", "8081"}) || !reflect.DeepEqual(dev.DependsOn, []string{"postgres"}) {
		t.Errorf("ports %v, depends on %v", dev.Ports, dev.DependsOn)
	}
	if dev.Env["HOST"] != "0.0.0.0" || dev.Env["PORT"] != "" || !strings.Contains(dev.Env["DATABASE_URL"], "@postgres:5432/") {
		t.Errorf("env = %v", dev.Env)
	}

	// Guesses follow the apps into the sandbox, so their comments land on
	// the right lines.
	if reason := draft.Guesses["services.dev.ports[0]"]; !strings.HasPrefix(reason, "api: port 3000 is a guess") {
		t.Errorf("port guess = %q (guesses %v)", reason, draft.Guesses)
	}
	if draft.Guesses["services.dev.before"] == "" {
		t.Error("the library build isn't marked as a guess")
	}
	content, err := draft.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), `- "3000" # TODO(offload): api: port 3000 is a guess`) {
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
