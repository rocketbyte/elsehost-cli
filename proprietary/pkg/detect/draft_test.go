// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"strings"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

func TestDraftMarksGuesses(t *testing.T) {
	root := writeTree(t, map[string]string{
		"package.json": `{"scripts":{"start":"node server.js"},"dependencies":{"express":"4.0.0"}}`,
	})
	draft := mustRun(t, root).Draft(DraftOptions{SeparateServices: true})
	data, err := draft.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "    ports: # TODO(elsehost): port 3000 is a guess") {
		t.Errorf("guessed port isn't marked:\n%s", text)
	}
	if !strings.HasPrefix(text, "# Elsehost project manifest") || !strings.Contains(text, "This file is yours") {
		t.Errorf("header is missing:\n%s", text)
	}
	if lines := draft.GuessList(); len(lines) != 1 || !strings.HasPrefix(lines[0], "services.my-project.ports: ") {
		t.Errorf("guesses = %v", lines)
	}
	if _, err := manifest.Parse(data); err != nil {
		t.Errorf("draft isn't valid: %v", err)
	}
}

func TestDraftForComposeProject(t *testing.T) {
	root := writeTree(t, map[string]string{
		"compose.yaml": "services:\n  web:\n    image: nginx\n",
		"package.json": `{"scripts":{"dev":"vite"},"devDependencies":{"vite":"6"}}`,
	})
	draft := mustRun(t, root).Draft(DraftOptions{SeparateServices: true})
	if draft.Manifest.Compose != "compose.yaml" || len(draft.Manifest.Services) != 0 || draft.Empty {
		t.Errorf("draft = %+v", draft.Manifest)
	}
	roundTrip(t, draft)
}

func TestDraftForUnknownProject(t *testing.T) {
	draft := mustRun(t, writeTree(t, map[string]string{"README.md": "hi"})).Draft(DraftOptions{})
	if !draft.Empty {
		t.Fatal("empty project not reported")
	}
	data, err := draft.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "# TODO(elsehost): Elsehost couldn't detect") || !strings.Contains(string(data), "\nversion: 1\n") {
		t.Errorf("empty draft:\n%s", data)
	}
	// The example must be a valid manifest once uncommented.
	var example strings.Builder
	example.WriteString("version: 1\n")
	inExample := false
	for _, line := range strings.Split(string(data), "\n") {
		if line == "# services:" {
			inExample = true
		}
		if inExample && strings.HasPrefix(line, "# Or run") {
			break
		}
		if inExample {
			example.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "#"), " ") + "\n")
		}
	}
	if _, err := manifest.Parse([]byte(example.String())); err != nil {
		t.Errorf("the commented example isn't valid: %v\n%s", err, example.String())
	}
}

// TestWorkspaceLibraryBuilds checks that libraries the apps import from build
// output (which isn't synced) are built by the shared install task, with
// dependencies first.
func TestWorkspaceLibraryBuilds(t *testing.T) {
	root := writeTree(t, map[string]string{
		"package.json":        `{"name": "shop", "private": true, "packageManager": "pnpm@10.0.0"}`,
		"pnpm-workspace.yaml": "packages:\n  - apps/*\n  - packages/*\n",
		"pnpm-lock.yaml":      "lockfileVersion: '9.0'\n",
		"apps/api/package.json": `{"name": "api", "scripts": {"dev": "tsx watch src/main.ts"},
			"dependencies": {"@shop/core": "workspace:*", "fastify": "5.0.0"}}`,
		// core uses util, so util is built first; core has a build script,
		// and util only a tsconfig.json.
		"packages/core/package.json": `{"name": "@shop/core", "exports": {".": {"default": "./dist/index.js"}},
			"scripts": {"build": "tsc -b"}, "dependencies": {"@shop/util": "workspace:*"}}`,
		"packages/util/package.json":  `{"name": "@shop/util", "main": "dist/index.js"}`,
		"packages/util/tsconfig.json": `{}`,
		// Imported from source, so it isn't built.
		"packages/types/package.json": `{"name": "@shop/types", "main": "src/index.ts"}`,
	})
	report := mustRun(t, root)
	want := []string{"pnpm exec tsc -b packages/util", "(cd packages/core && pnpm run build)"}
	if strings.Join(report.Builds, "\n") != strings.Join(want, "\n") {
		t.Fatalf("builds = %q, want %q", report.Builds, want)
	}
	draft := report.Draft(DraftOptions{SeparateServices: true})
	install := roundTrip(t, draft).Services.Get(sharedInstallService)
	if install == nil || install.Script != strings.Join(want, " && ") {
		t.Fatalf("install service = %+v", install)
	}
	if draft.Guesses["services.install.script"] == "" {
		t.Error("the build isn't marked as a guess")
	}
}

// TestTurborepoBuildsItsOwnLibraries checks that Turborepo projects don't get
// library builds, since turbo runs the tasks an app depends on.
func TestTurborepoBuildsItsOwnLibraries(t *testing.T) {
	root := writeTree(t, map[string]string{
		"package.json":        `{"name": "shop", "private": true, "packageManager": "pnpm@10.0.0", "devDependencies": {"turbo": "2.3.3"}}`,
		"pnpm-workspace.yaml": "packages:\n  - apps/*\n  - packages/*\n",
		"turbo.json":          `{"tasks": {"dev": {"dependsOn": ["^build"]}}}`,
		"apps/api/package.json": `{"name": "api", "scripts": {"dev": "node server.js"},
			"dependencies": {"@shop/core": "workspace:*"}}`,
		"packages/core/package.json": `{"name": "@shop/core", "main": "dist/index.js", "scripts": {"build": "tsc"}}`,
	})
	if builds := mustRun(t, root).Builds; len(builds) != 0 {
		t.Errorf("builds = %q, want none", builds)
	}
}
