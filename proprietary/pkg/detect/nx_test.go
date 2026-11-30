// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"reflect"
	"strings"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

// TestNxProjectsOutsideWorkspaces finds every Nx project by its
// project.json, even when pnpm's workspaces exclude it, with targets that Nx
// plugins add, and the target's configurations as environments.
func TestNxProjectsOutsideWorkspaces(t *testing.T) {
	directory := writeTree(t, map[string]string{
		"package.json":        `{"name":"mono","private":true,"devDependencies":{"nx":"20.0.0"}}`,
		"pnpm-lock.yaml":      "lockfileVersion: '9.0'\n",
		"pnpm-workspace.yaml": "packages:\n  - '!apps/**'\n  - 'functions/api'\n",
		"nx.json": `{"plugins":[{"plugin":"@nx/vite/plugin","options":{"serveTargetName":"serve"}},
			{"plugin":"@nx/cypress/plugin","options":{"targetName":"e2e"}}]}`,
		"apps/team/api/project.json": `{"name":"team-api","projectType":"application","targets":{
			"serve":{"executor":"@nx/js:node","defaultConfiguration":"development","dependsOn":["build"],
			"configurations":{"production":{},"development":{}}}}}`,
		"apps/team/web/project.json":     `{"name":"team-web","projectType":"application","targets":{}}`,
		"apps/team/web/vite.config.ts":   "export default { server: { port: 3000 } }\n",
		"apps/team/web/.env.dev":         "API=dev\n",
		"apps/team/web/.env.prod":        "API=prod\n",
		"apps/team/web/.env.test":        "API=test\n",
		"apps/team/web/.env.local":       "SECRET=1\n",
		"apps/team/web/.env.example":     "API=\n",
		"apps/team/web/.env.test.local":  "SECRET=1\n",
		"apps/team/admin/project.json":   `{"name":"team-admin","projectType":"application"}`,
		"apps/team/admin/vite.config.ts": "export default { server: { port: 3000 } }\n",
		"apps/team/e2e/project.json":     `{"name":"team-e2e","projectType":"application","targets":{}}`,
		"functions/api/package.json":     `{"name":"fn","scripts":{"start":"node index.js"}}`,
		"functions/api/project.json":     `{"name":"fn","projectType":"application"}`,
		"libs/shared/project.json":       `{"name":"shared","projectType":"library"}`,
	})
	report, err := Run(directory)
	if err != nil {
		t.Fatal(err)
	}
	apps := map[string]App{}
	for _, app := range report.Apps {
		apps[app.Name] = app
	}
	for _, name := range []string{"team-api", "team-web", "team-admin", "fn"} {
		if _, ok := apps[name]; !ok {
			t.Errorf("%s wasn't found (found %v)", name, report.Apps)
		}
	}
	if _, ok := apps["team-e2e"]; ok {
		t.Error("an Nx project without a dev server target was found")
	}
	if web := apps["team-web"]; web.Framework != "vite" || len(web.Guesses) != 0 || web.Port != 3000 {
		t.Errorf("team-web: %+v", web)
	}
	if api := apps["team-api"]; !reflect.DeepEqual(api.Environments, []string{"development", "production"}) ||
		!reflect.DeepEqual(api.environmentArgs, manifest.EnvironmentArgs{
			{Name: "development", Args: "--configuration=development"}, {Name: "production", Args: "--configuration=production"}}) {
		t.Errorf("team-api: %+v", api)
	}

	// Vite's modes, from .env.<mode> files, under common names.
	if web := apps["team-web"]; !reflect.DeepEqual(web.environmentArgs, manifest.EnvironmentArgs{
		{Name: "development", Args: "--mode=dev"}, {Name: "test", Args: "--mode=test"}, {Name: "production", Args: "--mode=prod"}}) {
		t.Errorf("team-web environments: %+v", web.environmentArgs)
	}
	// Without mode files, a Vite app runs the same in every environment.
	if admin := apps["team-admin"]; admin.environmentArgs != nil {
		t.Errorf("team-admin environments: %+v", admin.environmentArgs)
	}

	draft := report.Draft(DraftOptions{})
	m := draft.Manifest
	if !reflect.DeepEqual(m.Environments.Names(), []string{"development", "test", "production"}) {
		t.Errorf("environments %v", m.Environments)
	}
	// The apps share a sandbox, so they listen on different ports.
	var sandbox = m.Services[0]
	for _, service := range m.Services {
		if len(service.Processes) > 0 {
			sandbox = service
		}
	}
	ports := map[uint16]bool{}
	for _, port := range sandbox.ParsedPorts() {
		if ports[port.Container] {
			t.Errorf("container port %d is used twice: %v", port.Container, sandbox.Ports)
		}
		ports[port.Container] = true
	}
	commands := ""
	for _, process := range sandbox.Processes {
		commands += process.Command + "\n"
	}
	if strings.Count(commands, "--port=") != 2 {
		t.Errorf("both Vite apps should move with --port (fn holds 3000):\n%s", commands)
	}
}

// TestNxSharedDependencies adds a database or cache for the workspace's
// dependencies only when an app reads its connection variable.
func TestNxSharedDependencies(t *testing.T) {
	files := map[string]string{
		"package.json":   `{"name":"mono","private":true,"dependencies":{"ioredis":"5.0.0"},"devDependencies":{"nx":"20.0.0"}}`,
		"pnpm-lock.yaml": "lockfileVersion: '9.0'\n",
		"nx.json":        `{}`,
		"apps/api/project.json": `{"name":"api","projectType":"application","targets":{
			"serve":{"executor":"@nx/js:node"}}}`,
		"apps/api/src/redis.ts": "const host = await config.get('api:REDIS_URL')\n",
	}
	report, err := Run(writeTree(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Services) != 0 || len(report.Notes) != 1 || !strings.Contains(report.Notes[0], `"ioredis"`) {
		t.Errorf("services %+v, notes %v", report.Services, report.Notes)
	}

	files["apps/api/src/redis.ts"] = "const redis = new Redis(process.env.REDIS_URL)\n"
	report, err = Run(writeTree(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Services) != 1 || report.Services[0].Kind != "redis" || len(report.Notes) != 0 {
		t.Errorf("services %+v, notes %v", report.Services, report.Notes)
	}
}
