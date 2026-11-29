// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Default language versions, used when a project doesn't specify one. Images
// are pinned to these minor or major versions so that rebuilds are stable.
const (
	defaultPythonVersion = "3.13"
	defaultGoVersion     = "1.25"
	defaultRubyVersion   = "3.4"
)

// detectApp detects a single app in dir, trying each language in turn. A
// Dockerfile is used only when no language matches, since development usually
// runs the source directly (with live reload) rather than a built image.
func (d *detector) detectApp(dir string) (App, bool) {
	detectors := []func(string) (App, bool){
		func(dir string) (App, bool) { return d.detectNodeApp(dir, dir) },
		d.detectPythonApp,
		d.detectGoApp,
		d.detectRubyApp,
		d.detectRustApp,
		d.detectDockerfileApp,
	}
	for _, detect := range detectors {
		if app, ok := detect(dir); ok {
			if dir == "." {
				d.applyDevcontainer(&app)
			}
			return app, true
		}
	}
	return App{}, false
}

// ---------------------------------------------------------------------------
// Python
// ---------------------------------------------------------------------------

// detectPythonApp detects a Django, FastAPI, Flask, or generic Python app.
func (d *detector) detectPythonApp(dir string) (App, bool) {
	hasPyproject := d.files.isFile(join(dir, "pyproject.toml"))
	hasRequirements := d.files.isFile(join(dir, "requirements.txt"))
	hasPipfile := d.files.isFile(join(dir, "Pipfile"))
	hasManage := d.files.isFile(join(dir, "manage.py"))
	if !hasPyproject && !hasRequirements && !hasPipfile && !hasManage {
		return App{}, false
	}
	deps := d.pythonDependencies(dir)
	version, versionSource := d.pythonVersion(dir)
	app := App{
		Name:         d.appNameFor(dir),
		Path:         dir,
		Language:     "python",
		Version:      version,
		Image:        "python:" + version + "-bookworm",
		Confidence:   ConfidenceHigh,
		Env:          map[string]string{"PYTHONUNBUFFERED": "1", "PIP_DISABLE_PIP_VERSION_CHECK": "1"},
		dependencies: deps,
	}
	app.Reasons = append(app.Reasons, fmt.Sprintf("Python %s (%s)", version, versionSource))

	// Choose how to install dependencies. Everything goes into .venv in the
	// app folder, so it persists on the server between runs.
	var run string
	switch {
	case d.files.isFile(join(dir, "uv.lock")):
		app.Install = "python -m pip install --user --quiet uv && python -m uv sync"
		run = "python -m uv run "
		app.Env["UV_LINK_MODE"] = "copy"
		app.Reasons = append(app.Reasons, "uv (uv.lock)")
	case d.files.isFile(join(dir, "poetry.lock")):
		app.Install = "python -m pip install --user --quiet poetry && python -m poetry install --no-root"
		run = "python -m poetry run "
		app.Env["POETRY_VIRTUALENVS_IN_PROJECT"] = "true"
		app.Reasons = append(app.Reasons, "Poetry (poetry.lock)")
	case hasPipfile:
		app.Install = "python -m pip install --user --quiet pipenv && python -m pipenv install --dev"
		run = "python -m pipenv run "
		app.Env["PIPENV_VENV_IN_PROJECT"] = "1"
		app.Reasons = append(app.Reasons, "Pipenv (Pipfile)")
	case hasRequirements:
		app.Install = "python -m venv .venv && .venv/bin/pip install --quiet -r requirements.txt"
		run = ".venv/bin/"
		app.Reasons = append(app.Reasons, "pip (requirements.txt)")
	default:
		app.Install = "python -m venv .venv && .venv/bin/pip install --quiet -e ."
		run = ".venv/bin/"
		app.Reasons = append(app.Reasons, "pip (pyproject.toml)")
	}
	python := run + "python"
	if run == ".venv/bin/" {
		python = ".venv/bin/python"
	}

	switch {
	case hasManage || deps["django"]:
		if !hasManage {
			return App{}, false
		}
		app.Framework = "django"
		app.Port = 8000
		app.Command = python + " manage.py runserver 0.0.0.0:8000"
		app.Reasons = append(app.Reasons, "Django (manage.py)")
	case deps["fastapi"] || deps["starlette"]:
		module := d.findPythonApp(dir, "FastAPI(", "Starlette(")
		app.Framework = "fastapi"
		app.Port = 8000
		if module == "" {
			module = "main:app"
			app.Confidence = ConfidenceLow
			app.Reasons = append(app.Reasons, "couldn't find the FastAPI() app, so \"main:app\" is a guess")
		} else {
			app.Reasons = append(app.Reasons, fmt.Sprintf("FastAPI app %s", module))
		}
		app.Command = run + "uvicorn " + module + " --host 0.0.0.0 --port 8000 --reload"
		if run == ".venv/bin/" {
			app.Command = ".venv/bin/uvicorn " + module + " --host 0.0.0.0 --port 8000 --reload"
		}
	case deps["flask"]:
		module := d.findPythonApp(dir, "Flask(")
		app.Framework = "flask"
		app.Port = 5000
		target := strings.TrimSuffix(module, ":app")
		if i := strings.Index(module, ":"); i >= 0 {
			target = module[:i]
		}
		if target == "" {
			target = "app"
			app.Confidence = ConfidenceLow
			app.Reasons = append(app.Reasons, "couldn't find the Flask() app, so \"app\" is a guess")
		}
		app.Command = run + "flask --app " + target + " run --host 0.0.0.0 --port 5000 --debug"
		if run == ".venv/bin/" {
			app.Command = ".venv/bin/flask --app " + target + " run --host 0.0.0.0 --port 5000 --debug"
		}
	default:
		entry := ""
		for _, name := range []string{"main.py", "app.py", "server.py", "run.py"} {
			if d.files.isFile(join(dir, name)) {
				entry = name
				break
			}
		}
		if entry == "" {
			return App{}, false
		}
		app.Command = python + " " + entry
		app.Port = 8000
		app.Confidence = ConfidenceLow
		app.Reasons = append(app.Reasons, fmt.Sprintf("runs %s; port 8000 is a guess (PORT is set to it)", entry))
	}
	app.Env["PORT"] = strconv.Itoa(app.Port)
	return app, true
}

// pythonDependencyPattern extracts a package name from a requirement line.
var pythonDependencyPattern = regexp.MustCompile(`(?i)^\s*["']?([a-z0-9][a-z0-9._-]*)`)

// pythonDependencies returns the dependency names of a Python app.
func (d *detector) pythonDependencies(dir string) map[string]bool {
	names := make(map[string]bool)
	add := func(line string) {
		if match := pythonDependencyPattern.FindStringSubmatch(line); match != nil {
			names[strings.ReplaceAll(strings.ToLower(match[1]), "_", "-")] = true
		}
	}
	for _, line := range strings.Split(d.files.readString(join(dir, "requirements.txt")), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "-") {
			add(line)
		}
	}
	// pyproject.toml and Pipfile: quoted requirement strings and "name = ..."
	// keys cover PEP 621, Poetry, and Pipenv without a full TOML parser.
	for _, file := range []string{"pyproject.toml", "Pipfile"} {
		for _, line := range strings.Split(d.files.readString(join(dir, file)), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "[") {
				continue
			}
			for _, quoted := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(line, -1) {
				add(quoted[1])
			}
			if key, _, ok := strings.Cut(line, "="); ok {
				add(strings.TrimSpace(key))
			}
		}
	}
	return names
}

// pythonVersion determines the Python version for an app.
func (d *detector) pythonVersion(dir string) (string, string) {
	for _, file := range []string{".python-version", "runtime.txt"} {
		if version := parseMajorMinor(d.files.readString(join(dir, file))); validPython(version) {
			return version, file
		}
	}
	match := regexp.MustCompile(`requires-python\s*=\s*["']([^"']+)["']`).FindStringSubmatch(d.files.readString(join(dir, "pyproject.toml")))
	if match != nil {
		constraint := strings.TrimSpace(match[1])
		if version := parseMajorMinor(constraint); validPython(version) {
			if strings.HasPrefix(constraint, ">") && pythonLess(version, defaultPythonVersion) {
				return defaultPythonVersion, "requires-python allows the current release"
			}
			return version, "requires-python"
		}
	}
	return defaultPythonVersion, "default"
}

// validPython indicates whether a Python version is a supported 3.x release.
func validPython(version string) bool {
	major, minor, ok := strings.Cut(version, ".")
	return ok && major == "3" && atoi(minor) >= 8 && atoi(minor) <= 30
}

// pythonLess compares "3.x" versions.
func pythonLess(a, b string) bool {
	_, aMinor, _ := strings.Cut(a, ".")
	_, bMinor, _ := strings.Cut(b, ".")
	return atoi(aMinor) < atoi(bMinor)
}

// findPythonApp finds the module that creates a web app object (such as
// "app = FastAPI()") and returns it as "module:variable".
func (d *detector) findPythonApp(dir string, constructors ...string) string {
	assignment := regexp.MustCompile(`(?m)^([A-Za-z_][A-Za-z0-9_]*)\s*(?::[^=]+)?=\s*(?:\w+\.)?(\w+\()`)
	candidates := []string{"main.py", "app.py", "server.py", "api.py", "app/main.py", "src/main.py", "app/__init__.py", "src/app.py", "api/main.py"}
	for _, file := range candidates {
		content := d.files.readString(join(dir, file))
		if content == "" {
			continue
		}
		for _, match := range assignment.FindAllStringSubmatch(content, -1) {
			for _, constructor := range constructors {
				if match[2] == constructor {
					module := strings.TrimSuffix(strings.ReplaceAll(strings.TrimSuffix(file, ".py"), "/", "."), ".__init__")
					return module + ":" + match[1]
				}
			}
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Go
// ---------------------------------------------------------------------------

// detectGoApp detects a Go program.
func (d *detector) detectGoApp(dir string) (App, bool) {
	goMod := d.files.readString(join(dir, "go.mod"))
	if goMod == "" {
		return App{}, false
	}
	target := ""
	if d.files.isFile(join(dir, "main.go")) {
		target = "."
	} else {
		var commands []string
		for _, sub := range d.files.subdirs(join(dir, "cmd")) {
			if d.files.isFile(join(sub, "main.go")) {
				commands = append(commands, sub)
			}
		}
		if len(commands) == 0 {
			return App{}, false
		}
		// Prefer a command named like a server.
		target = commands[0]
		for _, command := range commands {
			switch path.Base(command) {
			case "server", "api", "web", "app", d.appNameFor(dir):
				target = command
			}
		}
		target = "./" + strings.TrimPrefix(target, dir+"/")
		if dir == "." {
			target = "./" + strings.TrimPrefix(target, "./")
		}
	}

	version := defaultGoVersion
	source := "default"
	if match := regexp.MustCompile(`(?m)^go\s+(\d+\.\d+)`).FindStringSubmatch(goMod); match != nil {
		version, source = match[1], "go.mod"
	}
	app := App{
		Name:       d.appNameFor(dir),
		Path:       dir,
		Language:   "go",
		Version:    version,
		Image:      "golang:" + version + "-bookworm",
		Install:    "go mod download",
		Command:    "go run " + target,
		Port:       8080,
		Confidence: ConfidenceLow,
		Env:        map[string]string{"PORT": "8080", "HOST": "0.0.0.0"},
		Reasons: []string{
			fmt.Sprintf("Go %s (%s), runs %s", version, source, target),
			"port 8080 is a guess (PORT is set to it)",
		},
		dependencies: goDependencies(goMod),
	}
	if d.files.isFile(join(dir, ".air.toml")) {
		app.Command = "go run github.com/air-verse/air@v1"
		app.Reasons = append(app.Reasons, "live reload with Air (.air.toml)")
	}
	return app, true
}

// goDependencies returns the module paths required by go.mod.
func goDependencies(goMod string) map[string]bool {
	names := make(map[string]bool)
	for _, line := range strings.Split(goMod, "\n") {
		fields := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "require "))
		if len(fields) >= 2 && strings.Contains(fields[0], ".") {
			names[strings.ToLower(fields[0])] = true
		}
	}
	return names
}

// ---------------------------------------------------------------------------
// Ruby
// ---------------------------------------------------------------------------

// detectRubyApp detects a Rails or Rack app.
func (d *detector) detectRubyApp(dir string) (App, bool) {
	gemfile := d.files.readString(join(dir, "Gemfile"))
	if gemfile == "" {
		return App{}, false
	}
	deps := make(map[string]bool)
	for _, match := range regexp.MustCompile(`(?m)^\s*gem\s+["']([^"']+)["']`).FindAllStringSubmatch(gemfile, -1) {
		deps[strings.ToLower(match[1])] = true
	}
	version, source := defaultRubyVersion, "default"
	if v := parseMajorMinor(d.files.readString(join(dir, ".ruby-version"))); v != "" {
		version, source = v, ".ruby-version"
	}
	app := App{
		Name:       d.appNameFor(dir),
		Path:       dir,
		Language:   "ruby",
		Version:    version,
		Image:      "ruby:" + version + "-bookworm",
		Install:    "bundle install",
		Confidence: ConfidenceHigh,
		// Gems go into the app folder so that they persist on the server.
		Env:          map[string]string{"BUNDLE_PATH": "vendor/bundle"},
		Ignores:      []string{path.Join("/", dir, "vendor/bundle")},
		Reasons:      []string{fmt.Sprintf("Ruby %s (%s)", version, source)},
		dependencies: deps,
	}
	switch {
	case deps["rails"] || d.files.isFile(join(dir, "config/application.rb")):
		app.Framework = "rails"
		app.Port = 3000
		app.Command = "bin/rails server -b 0.0.0.0 -p 3000"
		app.Env["RAILS_ENV"] = "development"
		app.Reasons = append(app.Reasons, "Rails")
	case d.files.isFile(join(dir, "config.ru")):
		app.Framework = "rack"
		app.Port = 9292
		app.Command = "bundle exec rackup -o 0.0.0.0 -p 9292"
		app.Reasons = append(app.Reasons, "Rack (config.ru)")
	default:
		return App{}, false
	}
	app.Env["PORT"] = strconv.Itoa(app.Port)
	return app, true
}

// ---------------------------------------------------------------------------
// Rust
// ---------------------------------------------------------------------------

// detectRustApp detects a Rust binary crate.
func (d *detector) detectRustApp(dir string) (App, bool) {
	cargo := d.files.readString(join(dir, "Cargo.toml"))
	if cargo == "" || (!d.files.isFile(join(dir, "src/main.rs")) && !strings.Contains(cargo, "[[bin]]")) {
		return App{}, false
	}
	deps := make(map[string]bool)
	inDependencies := false
	for _, line := range strings.Split(cargo, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inDependencies = strings.Contains(line, "dependencies")
			continue
		}
		if key, value, ok := strings.Cut(line, "="); ok && inDependencies {
			deps[strings.ToLower(strings.TrimSpace(key))] = true
			// Database drivers are often enabled as features (as in sqlx).
			for _, feature := range []string{"postgres", "mysql", "redis", "mongodb"} {
				if strings.Contains(value, `"`+feature) {
					deps["feature:"+feature] = true
				}
			}
		}
	}
	return App{
		Name:       d.appNameFor(dir),
		Path:       dir,
		Language:   "rust",
		Image:      "rust:1-bookworm",
		Install:    "cargo fetch",
		Command:    "cargo run",
		Port:       8080,
		Confidence: ConfidenceLow,
		Env:        map[string]string{"PORT": "8080", "HOST": "0.0.0.0"},
		// Build output stays on the server.
		Ignores:      []string{path.Join("/", dir, "target")},
		Reasons:      []string{"Rust (Cargo.toml)", "port 8080 is a guess (PORT is set to it)"},
		dependencies: deps,
	}, true
}

// ---------------------------------------------------------------------------
// Dockerfile
// ---------------------------------------------------------------------------

// detectDockerfileApp uses an app's own Dockerfile.
func (d *detector) detectDockerfileApp(dir string) (App, bool) {
	dockerfile := join(dir, "Dockerfile")
	content := d.files.readString(dockerfile)
	if content == "" {
		return App{}, false
	}
	app := App{
		Name:       d.appNameFor(dir),
		Path:       dir,
		Language:   "docker",
		Dockerfile: dockerfile,
		Confidence: ConfidenceMedium,
		Reasons:    []string{"built from " + dockerfile},
	}
	if match := regexp.MustCompile(`(?mi)^\s*EXPOSE\s+(\d+)`).FindStringSubmatch(content); match != nil && validPort(atoi(match[1])) {
		app.Port = atoi(match[1])
		app.Reasons = append(app.Reasons, fmt.Sprintf("port %d from EXPOSE", app.Port))
	} else {
		app.Confidence = ConfidenceLow
		app.Reasons = append(app.Reasons, "the Dockerfile doesn't EXPOSE a port; set one in offload.config.yml")
	}
	app.Reasons = append(app.Reasons, "code changes need a rebuild (offload down, then offload up)")
	return app, true
}

// ---------------------------------------------------------------------------
// Dev containers
// ---------------------------------------------------------------------------

// devcontainerJSON holds the devcontainer.json fields that detection uses.
type devcontainerJSON struct {
	Image             string            `json:"image"`
	ForwardPorts      []any             `json:"forwardPorts"`
	ContainerEnv      map[string]string `json:"containerEnv"`
	PostCreateCommand any               `json:"postCreateCommand"`
}

// imageReferencePattern matches container image references.
var imageReferencePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:@-]*$`)

// applyDevcontainer uses the image, port, and environment from a dev
// container definition, since it describes the environment the developers
// already use. Dev containers built from a Dockerfile or Compose file are left
// to those files.
func (d *detector) applyDevcontainer(app *App) {
	for _, file := range []string{".devcontainer/devcontainer.json", ".devcontainer.json"} {
		data, ok := d.files.read(file)
		if !ok {
			continue
		}
		var config devcontainerJSON
		if err := json.Unmarshal(stripJSONComments(data), &config); err != nil {
			d.step(StepWarn, "%s couldn't be read: %v", file, err)
			return
		}
		if config.Image == "" || app.Language == "docker" {
			d.step(StepInfo, "%s doesn't name an image, so it isn't used.", file)
			return
		}
		if !imageReferencePattern.MatchString(config.Image) {
			d.step(StepWarn, "%s: image %q isn't a valid image reference.", file, config.Image)
			return
		}
		app.Image = config.Image
		app.Reasons = append(app.Reasons, "image from "+file)
		for _, port := range config.ForwardPorts {
			if number, ok := port.(float64); ok && validPort(int(number)) {
				app.Port = int(number)
				app.Env["PORT"] = strconv.Itoa(app.Port)
				app.Reasons = append(app.Reasons, fmt.Sprintf("port %d from forwardPorts", app.Port))
				break
			}
		}
		for key, value := range config.ContainerEnv {
			if envNamePattern.MatchString(key) && !strings.Contains(value, "${") {
				app.Env[key] = value
			}
		}
		if command, ok := config.PostCreateCommand.(string); ok && strings.TrimSpace(command) != "" {
			app.Install = command
			app.Reasons = append(app.Reasons, "install command from postCreateCommand")
		}
		d.step(StepFound, "Using the dev container image %s from %s.", config.Image, file)
		return
	}
}

// envNamePattern matches environment variable names.
var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// stripJSONComments removes // and /* */ comments and trailing commas from
// JSONC (as used by devcontainer.json), leaving strings intact.
func stripJSONComments(data []byte) []byte {
	var out bytes.Buffer
	inString, escaped := false, false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if inString {
			out.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		switch {
		case c == '"':
			inString = true
			out.WriteByte(c)
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
			out.WriteByte('\n')
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			i += 2
			for i+1 < len(data) && !(data[i] == '*' && data[i+1] == '/') {
				i++
			}
			i++
		default:
			out.WriteByte(c)
		}
	}
	return regexp.MustCompile(`,(\s*[}\]])`).ReplaceAll(out.Bytes(), []byte("$1"))
}
