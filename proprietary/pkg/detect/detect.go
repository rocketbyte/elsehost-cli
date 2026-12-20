// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package detect works out how to run a project that has no Compose file. It
// recognizes monorepos (Nx, Turborepo, and npm, pnpm, or Yarn workspaces),
// multi-folder layouts (such as frontend/ and backend/), and single apps in
// Node.js, Python, Go, Ruby, and Rust, along with the databases they use.
//
// Detection only reads files. It never executes project code, never follows
// symbolic links out of the project, and reads a bounded number of bytes, so
// it's safe to run on any folder. Every decision is recorded as a Step so that
// users can see why something was chosen and correct it.
package detect

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/compose"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

// Confidence describes how sure detection is about an app's settings.
type Confidence string

const (
	// ConfidenceHigh means the settings come from explicit project files.
	ConfidenceHigh Confidence = "high"
	// ConfidenceMedium means the settings follow framework conventions.
	ConfidenceMedium Confidence = "medium"
	// ConfidenceLow means some settings (usually the port) are guesses.
	ConfidenceLow Confidence = "low"
)

// StepLevel classifies a detection step.
type StepLevel string

const (
	// StepInfo describes progress.
	StepInfo StepLevel = "info"
	// StepFound describes something that was recognized.
	StepFound StepLevel = "found"
	// StepSkip describes something that was deliberately not used.
	StepSkip StepLevel = "skip"
	// StepWarn describes something the user should check.
	StepWarn StepLevel = "warn"
)

// Step is one human-readable detection decision.
type Step struct {
	// Level classifies the step.
	Level StepLevel `json:"level"`
	// Message describes the step.
	Message string `json:"message"`
}

// Workspace describes a monorepo.
type Workspace struct {
	// Tool is the monorepo tool: "nx", "turborepo", "pnpm", "npm", "yarn",
	// "bun", or "lerna".
	Tool string `json:"tool"`
	// PackageManager is the JavaScript package manager for the repository.
	PackageManager string `json:"packageManager"`

	// nodeVersion is the Node.js major version that the workspace root
	// declares, and nodeSource where; zero if it doesn't declare one.
	nodeVersion int
	nodeSource  string
}

// App is something to run in its own container.
type App struct {
	// Name is the app's name, valid as a Compose service name.
	Name string `json:"name"`
	// Path is the app's folder relative to the project root, in POSIX form.
	// The project root is ".".
	Path string `json:"path"`
	// Language is the app's language: "node", "python", "go", "ruby",
	// "rust", or "docker" for apps built from their own Dockerfile.
	Language string `json:"language"`
	// Framework is the recognized framework, if any.
	Framework string `json:"framework,omitempty"`
	// Version is the language version, such as "22" or "3.12".
	Version string `json:"version,omitempty"`
	// Image is the container image to run the app in. It's empty for apps
	// built from a Dockerfile.
	Image string `json:"image,omitempty"`
	// Dockerfile is the Dockerfile path relative to the project root, for
	// apps built from their own Dockerfile.
	Dockerfile string `json:"dockerfile,omitempty"`
	// WorkingDir is the folder, relative to the project root, that the
	// command runs in. It's usually Path, but Nx targets run from the root.
	WorkingDir string `json:"workingDir"`
	// Install is the shell command that installs dependencies, if any.
	Install string `json:"install,omitempty"`
	// InstallDir is the folder, relative to the project root, that Install
	// runs in. Apps in one workspace share it.
	InstallDir string `json:"installDir,omitempty"`
	// PackageManager is the JavaScript package manager (such as "pnpm" or
	// "pnpm@9.15.0") that the container provides, if the image lacks it.
	PackageManager string `json:"packageManager,omitempty"`
	// Command is the shell command that starts the app.
	Command string `json:"command"`
	// Port is the port the app listens on inside its container, or zero if
	// it doesn't serve anything.
	Port int `json:"port,omitempty"`
	// LocalPort is the port to open the app at on this computer, if it
	// differs from Port.
	LocalPort int `json:"localPort,omitempty"`
	// Env holds extra environment variables for the app.
	Env map[string]string `json:"env,omitempty"`
	// Confidence describes how sure detection is about these settings.
	Confidence Confidence `json:"confidence"`
	// Reasons explain where the settings came from.
	Reasons []string `json:"reasons"`
	// Ignores are extra sync ignore patterns this app needs (such as Rust's
	// target folder).
	Ignores []string `json:"ignores,omitempty"`
	// Uses are the names of the supporting services the app connects to.
	Uses []string `json:"uses,omitempty"`
	// Guesses are settings that detection assumed rather than read from the
	// project, keyed by field ("ports" or "script"), with the reason.
	Guesses map[string]string `json:"guesses,omitempty"`
	// Environments are the environments the app can run in, its default
	// first (from an Nx target's configurations, or Vite's modes).
	Environments []string `json:"environments,omitempty"`
	// environmentArgs are the app's arguments in each environment.
	environmentArgs manifest.EnvironmentArgs
	// sharedDependencies indicates that the app's dependencies are the
	// whole workspace's (an Nx app without a package.json of its own), so
	// they don't show what this app uses.
	sharedDependencies bool

	// dependencies are the app's dependency names (lowercase), used to
	// detect databases. They aren't part of the output.
	dependencies map[string]bool
	// task is how a task runner (Turborepo or Nx) starts the app, if one
	// does, so that a sandbox can run the tasks it depends on once.
	task *runnerTask
	// portFlag, if set, is a format (such as "--port=%d") for an argument
	// that sets the app's port, overriding its config, so that apps that
	// share a sandbox can listen on different ports.
	portFlag string
}

// Service is a supporting service, such as a database, that apps use.
type Service struct {
	// Name is the service name, valid as a Compose service name.
	Name string `json:"name"`
	// Kind is the service kind: "postgres", "mysql", "redis", or "mongo".
	Kind string `json:"kind"`
	// Reason explains why the service was added.
	Reason string `json:"reason"`
	// EnvVars are the names of the environment variables that apps receive
	// to connect to the service. Values are never reported because they may
	// hold credentials.
	EnvVars []string `json:"envVars"`
	// Image is the container image. When empty, the kind's default is used.
	Image string `json:"image,omitempty"`
	// LocalPort is the port to reach the service at on this computer, or
	// zero if only the project's apps can reach it.
	LocalPort int `json:"localPort,omitempty"`

	// credentials are the user, password, and database to configure, taken
	// from the project's own connection URL when it has one.
	credentials credentials
	// overrides maps environment variable names to the connection URLs apps
	// should receive. They may contain credentials.
	overrides map[string]string
}

// credentials configure a database service.
type credentials struct {
	user, password, database string
}

// Report is the result of detection.
type Report struct {
	// Directory is the absolute project directory.
	Directory string `json:"directory"`
	// ComposeFile is the Compose file in the project root, if any.
	ComposeFile string `json:"composeFile,omitempty"`
	// Workspace describes the monorepo, if the project is one.
	Workspace *Workspace `json:"workspace,omitempty"`
	// Apps are the apps that were found, sorted by name.
	Apps []App `json:"apps"`
	// Services are the supporting services that were found, sorted by name.
	Services []Service `json:"services"`
	// Ignores are extra paths that aren't synced to the server.
	Ignores []string `json:"ignores,omitempty"`
	// Builds are commands that build workspace libraries the apps import
	// from build output, which isn't synced, in the order to run them.
	Builds []string `json:"builds,omitempty"`
	// Steps describe every detection decision, in order.
	Steps []Step `json:"steps"`
	// Notes are things the developer should know about the draft, such as
	// services that weren't added.
	Notes []string `json:"notes,omitempty"`
}

// Limits keep detection fast and bounded on very large repositories.
const (
	// maxFileSize is the largest file that detection reads.
	maxFileSize = 1 << 20
	// maxApps is the most apps that detection reports.
	maxApps = 64
	// maxScanDepth is the deepest folder level that workspace globs and Nx
	// project searches descend to.
	maxScanDepth = 4
)

// skippedDirs are folders that never contain apps worth running.
var skippedDirs = map[string]bool{
	"node_modules": true, ".git": true, ".hg": true, ".svn": true, "dist": true, "build": true,
	".next": true, ".nuxt": true, ".turbo": true, ".venv": true, "venv": true, "__pycache__": true,
	"target": true, "vendor": true, ".offload": true, ".elsehost": true, "coverage": true, ".cache": true, "tmp": true,
}

// Run detects how to run the project in directory, which must be absolute.
func Run(directory string) (*Report, error) {
	files, err := newFS(directory)
	if err != nil {
		return nil, err
	}
	d := &detector{files: files, report: &Report{Directory: directory, Apps: []App{}, Services: []Service{}, Steps: []Step{}}}
	d.run()
	return d.report, nil
}

// detector holds detection state.
type detector struct {
	files  *fsys
	report *Report
	names  map[string]bool
	// packageManager is the workspace's package manager spec.
	packageManager string
}

// step records a detection step.
func (d *detector) step(level StepLevel, format string, arguments ...any) {
	d.report.Steps = append(d.report.Steps, Step{Level: level, Message: fmt.Sprintf(format, arguments...)})
}

// run performs detection.
func (d *detector) run() {
	// Note a Compose file, which callers normally prefer over detection.
	for _, name := range compose.DefaultFileNames {
		if d.files.isFile(name) {
			d.report.ComposeFile = name
			d.step(StepFound, "Found %s, so the project runs with it.", name)
			break
		}
	}

	// Look for a monorepo first, then a single app at the root, then apps in
	// immediate subfolders (such as frontend/ and backend/).
	if d.detectWorkspace() {
		// Apps were added by the workspace detector.
	} else if app, ok := d.detectApp("."); ok {
		d.addApp(app)
	} else {
		d.step(StepInfo, "No app at the top level; looking in subfolders.")
		for _, dir := range d.files.subdirs(".") {
			if len(d.report.Apps) >= maxApps {
				break
			}
			if app, ok := d.detectApp(dir); ok {
				d.addApp(app)
			}
		}
	}

	if len(d.report.Apps) == 0 {
		d.step(StepWarn, "Couldn't work out how to run this project. Describe its services in elsehost.yaml.")
	}

	// Detect databases and other services the apps use.
	d.detectServices()

	sort.Slice(d.report.Apps, func(i, j int) bool { return d.report.Apps[i].Name < d.report.Apps[j].Name })
	sort.Slice(d.report.Services, func(i, j int) bool { return d.report.Services[i].Name < d.report.Services[j].Name })
}

// addApp adds an app with a unique, valid name and records it.
func (d *detector) addApp(app App) {
	if len(d.report.Apps) >= maxApps {
		d.step(StepWarn, "Stopped after %d apps; add the rest to elsehost.yaml.", maxApps)
		return
	}
	if d.names == nil {
		d.names = make(map[string]bool)
	}
	base := ServiceName(app.Name)
	if base == "" || reservedNames[base] {
		base = "app-" + base
		base = strings.TrimSuffix(base, "-")
	}
	name := base
	for i := 2; d.names[name]; i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	d.names[name] = true
	app.Name = name
	if app.WorkingDir == "" {
		app.WorkingDir = app.Path
	}
	if app.Reasons == nil {
		app.Reasons = []string{}
	}
	d.report.Apps = append(d.report.Apps, app)

	description := app.Language
	if app.Framework != "" {
		description = app.Framework
	}
	where := app.Path
	if where == "." {
		where = "project root"
	}
	runs := "runs the image it builds"
	if app.Command != "" {
		runs = fmt.Sprintf("runs %q", app.Command)
	}
	port := "with no port"
	if app.Port != 0 {
		port = fmt.Sprintf("on port %d", app.Port)
	}
	d.step(StepFound, "%s (%s): %s app, %s %s.", name, where, description, runs, port)
	if len(app.Guesses) > 0 {
		fields := make([]string, 0, len(app.Guesses))
		for field := range app.Guesses {
			fields = append(fields, field)
		}
		sort.Strings(fields)
		guesses := make([]string, 0, len(fields))
		for _, field := range fields {
			guesses = append(guesses, app.Guesses[field])
		}
		d.step(StepWarn, "%s: check this: %s.", name, strings.Join(guesses, "; "))
	}
}

// Fields that guesses refer to.
const (
	guessPorts  = "ports"
	guessScript = "script"
)

// guess records a setting that detection assumed, lowering the app's
// confidence.
func (a *App) guess(field, reason string) {
	a.Confidence = ConfidenceLow
	a.Reasons = append(a.Reasons, reason)
	if a.Guesses == nil {
		a.Guesses = make(map[string]string)
	}
	if existing := a.Guesses[field]; existing != "" {
		reason = existing + "; " + reason
	}
	a.Guesses[field] = reason
}

// reservedNames are service names that generated projects use themselves.
var reservedNames = map[string]bool{"install": true}

// ServiceName converts text into a valid Compose service name: lowercase
// letters, digits, dashes, and underscores, starting with a letter or digit,
// at most 63 characters. It returns "" if nothing usable remains.
func ServiceName(text string) string {
	var builder strings.Builder
	for _, r := range strings.ToLower(text) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-':
			builder.WriteRune(r)
		case r == '/' || r == '.' || r == ' ' || r == '@':
			builder.WriteByte('-')
		}
	}
	name := strings.Trim(builder.String(), "-_")
	for strings.Contains(name, "--") {
		name = strings.ReplaceAll(name, "--", "-")
	}
	if len(name) > 63 {
		name = strings.TrimRight(name[:63], "-_")
	}
	return name
}

// appNameFor derives an app name from its path, falling back to the project
// folder name for the root.
func (d *detector) appNameFor(dir string) string {
	if dir == "." {
		return path.Base(strings.ReplaceAll(d.report.Directory, "\\", "/"))
	}
	return path.Base(dir)
}
