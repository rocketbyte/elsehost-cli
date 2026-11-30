// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

// Draft is a starting manifest built from detection. It's meant to be
// written once and then owned by the project's developers.
type Draft struct {
	// Manifest is the drafted manifest. It's invalid when Empty is set.
	Manifest *manifest.Manifest
	// Guesses are settings that detection assumed, keyed by field path
	// (such as "services.web.ports"), with the reason.
	Guesses map[string]string
	// Notes describe adjustments made while drafting, such as ports moved
	// because they were in use.
	Notes []string
	// Empty indicates that nothing runnable was found, so the manifest has
	// no services yet.
	Empty bool
}

// DraftOptions control drafting.
type DraftOptions struct {
	// PortInUse, if set, reports ports that are already taken (on this
	// computer or the server), so that services open at free local ports.
	PortInUse func(port int) bool
	// SeparateServices drafts one service per app instead of one sandbox
	// per toolchain.
	SeparateServices bool
}

// sharedInstallService is the name of the one-off service that installs a
// workspace's dependencies before its apps start.
const sharedInstallService = "install"

// serviceImages are the default images for supporting services, pinned to a
// major (or major.minor) version so that data stays compatible.
var serviceImages = map[string]string{
	"postgres": "postgres:17",
	"mysql":    "mysql:8.4",
	"redis":    "redis:7-alpine",
	"mongo":    "mongo:8",
}

// serviceData are the folders where supporting services keep their data.
var serviceData = map[string]string{
	"postgres": "/var/lib/postgresql/data",
	"mysql":    "/var/lib/mysql",
	"redis":    "/data",
	"mongo":    "/data/db",
}

// installFiles are the files whose changes rerun a language's install step.
var installFiles = map[string][]string{
	"node":   {"package.json", "package-lock.json", "npm-shrinkwrap.json", "pnpm-lock.yaml", "pnpm-workspace.yaml", "yarn.lock", "bun.lock", "bun.lockb"},
	"python": {"requirements.txt", "pyproject.toml", "uv.lock", "poetry.lock", "Pipfile", "Pipfile.lock"},
	"go":     {"go.mod", "go.sum"},
	"ruby":   {"Gemfile", "Gemfile.lock"},
	"rust":   {"Cargo.toml", "Cargo.lock"},
}

// Draft builds a starting manifest from the report. A project with a
// Compose file gets a manifest that runs it; otherwise every detected app
// and supporting service becomes a service.
func (r *Report) Draft(options DraftOptions) *Draft {
	draft := &Draft{Manifest: &manifest.Manifest{Version: manifest.Version}, Guesses: map[string]string{}}
	if r.ComposeFile != "" {
		draft.Manifest.Compose = r.ComposeFile
		return draft
	}
	if len(r.Apps) == 0 {
		draft.Empty = true
		return draft
	}

	ports := newPortAllocator(options.PortInUse)
	sharedInstall := r.sharedInstall()
	if sharedInstall != nil {
		script := "echo Dependencies are installed."
		if len(r.Builds) > 0 {
			// Libraries that the apps import from build output are built
			// once, here, before the apps start.
			script = strings.Join(r.Builds, " && ")
			draft.Guesses["services."+sharedInstallService+".script"] =
				"builds the workspace libraries that apps import from dist/ or build/, which aren't synced; check that this is how they're built"
		}
		draft.Manifest.Services = append(draft.Manifest.Services, &manifest.Service{
			Name:         sharedInstallService,
			Image:        sharedInstall.Image,
			Install:      withPackageManager(sharedInstall.Install, sharedInstall),
			InstallWatch: r.existingFiles(".", ".", installFiles["node"]),
			Script:       script,
			Once:         true,
		})
	}

	usesByService := make(map[string]Service, len(r.Services))
	for _, service := range r.Services {
		usesByService[service.Name] = service
	}
	var ignores []string
	for i := range r.Apps {
		app := &r.Apps[i]
		service := r.draftApp(app, sharedInstall)
		for _, use := range app.Uses {
			for key, value := range usesByService[use].overrides {
				if service.Env == nil {
					service.Env = map[string]string{}
				}
				service.Env[key] = value
			}
			service.DependsOn = append(service.DependsOn, use)
		}
		if app.Port != 0 {
			preferred := app.Port
			if app.LocalPort != 0 {
				preferred = app.LocalPort
			}
			local, note := ports.allocate(app.Name, preferred)
			service.Ports = []string{manifest.Port{Local: uint16(local), Container: uint16(app.Port)}.String()}
			if note != "" {
				draft.Notes = append(draft.Notes, note)
				draft.Guesses["services."+app.Name+".ports"] = note
			}
		}
		for field, reason := range app.Guesses {
			if field == guessScript && service.Script == "" {
				continue
			}
			key := "services." + app.Name + "." + field
			if existing := draft.Guesses[key]; existing != "" {
				reason = reason + "; " + existing
			}
			draft.Guesses[key] = reason
		}
		draft.Manifest.Services = append(draft.Manifest.Services, service)
		ignores = appendMissing(ignores, app.Ignores...)
	}

	for _, supporting := range r.Services {
		service := draftSupportingService(supporting)
		if supporting.LocalPort != 0 {
			container, _ := strconv.Atoi(defaultServicePort(supporting.Kind))
			local, note := ports.allocate(supporting.Name, supporting.LocalPort)
			service.Ports = []string{manifest.Port{Local: uint16(local), Container: uint16(container)}.String()}
			if note != "" {
				draft.Notes = append(draft.Notes, note)
			}
		}
		draft.Manifest.Services = append(draft.Manifest.Services, service)
	}

	draft.Manifest.Environments = manifest.NamedEnvironments(r.environments()...)
	draft.Manifest.Sync.Ignore = appendMissing(ignores, r.Ignores...)
	if !options.SeparateServices {
		r.sandbox(draft)
	}
	draft.Notes = append(draft.Notes, r.Notes...)
	sort.Strings(draft.Notes)
	return draft
}

// environments returns the environments that the apps can run in: the
// most common default first, then well-known ones from local to live.
func (r *Report) environments() []string {
	defaults := map[string]int{}
	var names []string
	for _, app := range r.Apps {
		for i, name := range app.Environments {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
			if i == 0 {
				defaults[name]++
			}
		}
	}
	common := ""
	for name, count := range defaults {
		if common == "" || count > defaults[common] || (count == defaults[common] && name < common) {
			common = name
		}
	}
	sortEnvironments(names, common)
	return names
}

// sharedInstall returns the app whose install step a workspace shares, so
// that it runs once instead of in every app at the same time, or nil.
func (r *Report) sharedInstall() *App {
	if r.Workspace == nil {
		return nil
	}
	for i := range r.Apps {
		app := &r.Apps[i]
		if app.Language == "node" && app.InstallDir == "." && app.Install != "" && app.Dockerfile == "" {
			return app
		}
	}
	return nil
}

// draftApp drafts the service for an app, without ports or supporting
// services.
func (r *Report) draftApp(app *App, sharedInstall *App) *manifest.Service {
	service := &manifest.Service{Name: app.Name}
	if app.Dockerfile != "" {
		// Apps with their own Dockerfile run the image it builds.
		service.Build = &manifest.Build{Context: path.Dir(app.Dockerfile)}
		if base := path.Base(app.Dockerfile); base != "Dockerfile" {
			service.Build.Dockerfile = base
		}
	} else {
		service.Image = app.Image
		service.Script = app.Command
		service.Environments = app.environmentArgs
		if app.WorkingDir != "" && app.WorkingDir != "." {
			service.WorkingDir = app.WorkingDir
		}
		workingDir := orDot(app.WorkingDir)
		installDir := orDot(app.InstallDir)
		if app.InstallDir == "" {
			installDir = orDot(app.Path)
		}
		if sharedInstall != nil && app.Language == "node" && app.InstallDir == "." {
			service.DependsOn = append(service.DependsOn, sharedInstallService)
		} else if app.Install != "" {
			service.Install = withPackageManager(app.Install, app)
			if installDir != workingDir {
				service.Install = fmt.Sprintf("cd %s && %s", shellWord(relativePath(workingDir, installDir)), service.Install)
			}
			service.InstallWatch = r.existingFiles(workingDir, installDir, installFiles[app.Language])
		}
	}
	if len(app.Env) > 0 {
		service.Env = make(map[string]string, len(app.Env))
		for key, value := range app.Env {
			service.Env[key] = value
		}
	}
	return service
}

// draftSupportingService drafts a database or cache: a pinned image, the
// credentials the project's apps expect, a data volume, and a health check
// that dependents wait for.
func draftSupportingService(supporting Service) *manifest.Service {
	image := supporting.Image
	if image == "" {
		image = serviceImages[supporting.Kind]
	}
	service := &manifest.Service{
		Name:    supporting.Name,
		Image:   image,
		Volumes: []string{supporting.Name + "-data:" + serviceData[supporting.Kind]},
	}
	creds := supporting.credentials
	switch supporting.Kind {
	case "postgres":
		service.Env = map[string]string{"POSTGRES_USER": creds.user, "POSTGRES_PASSWORD": creds.password, "POSTGRES_DB": creds.database}
		service.Healthcheck = &manifest.Healthcheck{Test: `pg_isready -U "$POSTGRES_USER" -d "$POSTGRES_DB"`}
	case "mysql":
		service.Env = map[string]string{"MYSQL_DATABASE": creds.database, "MYSQL_ROOT_PASSWORD": creds.password}
		if creds.user != "root" {
			service.Env["MYSQL_USER"], service.Env["MYSQL_PASSWORD"] = creds.user, creds.password
		}
		service.Healthcheck = &manifest.Healthcheck{Test: "mysqladmin ping -h 127.0.0.1 --silent"}
	case "redis":
		service.Healthcheck = &manifest.Healthcheck{Test: "redis-cli ping | grep -q PONG"}
		if creds.password != "" {
			service.Command = "redis-server --requirepass " + creds.password
			service.Env = map[string]string{"REDISCLI_AUTH": creds.password}
		}
	case "mongo":
		service.Env = map[string]string{
			"MONGO_INITDB_ROOT_USERNAME": creds.user,
			"MONGO_INITDB_ROOT_PASSWORD": creds.password,
			"MONGO_INITDB_DATABASE":      creds.database,
		}
		service.Healthcheck = &manifest.Healthcheck{Test: `mongosh --quiet --eval "db.adminCommand('ping').ok" | grep -q 1`}
	}
	return service
}

// withPackageManager makes sure an install step can run a package manager
// that newer Node.js images no longer provide through Corepack.
func withPackageManager(install string, app *App) string {
	manager := strings.SplitN(app.PackageManager, "@", 2)[0]
	if manager == "" || manager == "npm" || app.Language != "node" {
		return install
	}
	major, err := strconv.Atoi(strings.SplitN(app.Version, ".", 2)[0])
	if err != nil || major < 25 {
		return install
	}
	return fmt.Sprintf("command -v %s >/dev/null || npm install --global --prefix \"$HOME/.local\" %s; %s",
		manager, shellWord(app.PackageManager), install)
}

// existingFiles returns the files, among candidates in installDir, that
// exist, relative to workingDir.
func (r *Report) existingFiles(workingDir, installDir string, candidates []string) []string {
	var files []string
	for _, candidate := range candidates {
		projectPath := path.Join(installDir, candidate)
		if info, err := os.Lstat(filepath.Join(r.Directory, filepath.FromSlash(projectPath))); err == nil && info.Mode().IsRegular() {
			files = append(files, relativePath(workingDir, projectPath))
		}
	}
	return files
}

// relativePath returns target relative to base; both are clean project
// paths in POSIX form.
func relativePath(base, target string) string {
	relative, err := filepath.Rel(filepath.FromSlash(base), filepath.FromSlash(target))
	if err != nil {
		return target
	}
	return filepath.ToSlash(relative)
}

// shellWord quotes a value for a POSIX shell when it needs quoting.
func shellWord(value string) string {
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("@%+=:,./_-", r)) {
			return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
		}
	}
	return value
}

// orDot returns value, or "." if it's empty.
func orDot(value string) string {
	if value == "" {
		return "."
	}
	return value
}

// appendMissing appends values that aren't already present.
func appendMissing(items []string, values ...string) []string {
	for _, value := range values {
		if !containsString(items, value) {
			items = append(items, value)
		}
	}
	return items
}

// portAllocator hands out distinct local ports, preferring each service's
// own port and skipping ports that are in use.
type portAllocator struct {
	inUse func(int) bool
	used  map[int]string
}

// newPortAllocator creates an allocator. inUse may be nil.
func newPortAllocator(inUse func(int) bool) *portAllocator {
	return &portAllocator{inUse: inUse, used: map[int]string{}}
}

// allocate returns a free local port for a service, and a note if it isn't
// the preferred one.
func (p *portAllocator) allocate(name string, preferred int) (int, string) {
	taken := func(port int) bool {
		return p.used[port] != "" || p.inUse != nil && p.inUse(port)
	}
	port := preferred
	for taken(port) && port < 65535 && port < preferred+100 {
		port++
	}
	var note string
	if port != preferred {
		owner := p.used[preferred]
		if owner == "" {
			owner = "another program"
		} else {
			owner = "service " + strconv.Quote(owner)
		}
		note = fmt.Sprintf("%s: local port %d is taken by %s, so it opens at localhost:%d instead", name, preferred, owner, port)
	}
	p.used[port] = name
	return port, note
}

// draftHeader introduces a scaffolded manifest.
const draftHeader = `Offload project manifest: how this project runs on a server.

Created by "offload init" from what it detected. This file is yours: edit
it and commit it. Offload never changes it; run "offload detect" to compare
it with what Offload would detect today.

Each service runs in one of three ways:
  script: a command run in a container from "image", with the project
          mounted at /workspace, so edits apply without rebuilding
  image:  a ready-made image, such as a database
  build:  an image built from a Dockerfile
Hooks (before_start, after_start, before_stop, after_stop) run commands on
the server, or on this computer with {local: <command>}.

Lines marked TODO(offload) are guesses: check them.`

// emptyFooter shows how to describe a project that detection couldn't.
const emptyFooter = `TODO(offload): Offload couldn't detect how to run this project. Describe
its services, for example:

services:
  web:
    image: node:22-bookworm      # the toolchain the script runs in
    install: npm install         # reruns when install_watch files change
    install_watch: [package.json, package-lock.json]
    script: npm run dev -- --host 0.0.0.0
    ports: ["3000"]              # or "8080:3000" to open it at localhost:8080
    depends_on: [db]
  db:
    image: postgres:17
    env: {POSTGRES_PASSWORD: app}
    volumes: ["db-data:/var/lib/postgresql/data"]
    healthcheck: pg_isready -U postgres

Or run a Compose file with: compose: compose.yaml`

// Marshal writes the draft as a commented offload.yml.
func (d *Draft) Marshal() ([]byte, error) {
	comments := make(map[string]string, len(d.Guesses))
	for field, reason := range d.Guesses {
		comments[field] = "TODO(offload): " + reason
	}
	options := manifest.MarshalOptions{Header: draftHeader, Comments: comments}
	if d.Empty {
		options.Footer = emptyFooter
	}
	return manifest.Marshal(d.Manifest, options)
}

// GuessList returns the guesses as "field: reason" lines, sorted by field.
func (d *Draft) GuessList() []string {
	fields := make([]string, 0, len(d.Guesses))
	for field := range d.Guesses {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	lines := make([]string, 0, len(fields))
	for _, field := range fields {
		lines = append(lines, field+": "+d.Guesses[field])
	}
	return lines
}
