// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

// detectWorkspace detects a JavaScript monorepo at the project root and adds
// one app per runnable workspace package. It reports whether the project is a
// monorepo.
func (d *detector) detectWorkspace() bool {
	root, hasRoot := d.readPackageJSON(".")
	patterns, source := d.workspacePatterns(root)
	nx := d.files.isFile("nx.json")
	turbo := d.files.isFile("turbo.json") && hasRoot && root.dependencyNames()["turbo"]
	if len(patterns) == 0 && !nx {
		return false
	}

	packageManager, packageManagerVersion := d.nodePackageManager(".")
	tool := packageManager
	switch {
	case nx:
		tool = "nx"
	case turbo:
		tool = "turborepo"
	case source == "lerna.json":
		tool = "lerna"
	}
	d.report.Workspace = &Workspace{Tool: tool, PackageManager: packageManager}
	rootPkg, _ := d.readPackageJSON(".")
	if rootPkg == nil {
		rootPkg = &packageJSON{}
	}
	if version, source := d.nodeVersion(".", ".", rootPkg); source != "default LTS" {
		d.report.Workspace.nodeVersion, d.report.Workspace.nodeSource = version, source
	}
	switch tool {
	case "nx":
		d.step(StepFound, "Nx monorepo (nx.json), using %s.", packageManager)
	case "turborepo":
		d.step(StepFound, "Turborepo monorepo (turbo.json), using %s.", packageManager)
	default:
		d.step(StepFound, "%s workspace (%s).", workspaceToolName(tool), source)
	}
	d.step(StepInfo, "Dependencies are installed once for the whole workspace, then each app runs in its own container.")

	var dirs []string
	excluded := make(map[string]bool)
	for _, pattern := range patterns {
		if strings.HasPrefix(pattern, "!") {
			for _, dir := range d.files.glob(strings.TrimPrefix(pattern, "!")) {
				excluded[dir] = true
			}
			continue
		}
		dirs = append(dirs, d.files.glob(pattern)...)
	}
	// Nx finds projects by their project.json files, wherever they are and
	// whether or not the package manager's workspaces include them (they
	// often exclude apps, which only Nx builds), so do the same.
	if nx {
		for _, dir := range d.nxProjectDirs() {
			dirs = append(dirs, dir)
			delete(excluded, dir)
		}
	}
	sort.Strings(dirs)
	dirs = dedupe(dirs)

	runner := packageManagerRunner(packageManager)
	d.packageManager = packageManagerSpec(packageManager, packageManagerVersion)
	var found, libraries int
	// Package manifests by folder, to work out which libraries the apps use.
	workspacePackages := make(map[string]*packageJSON)
	appDirs := make(map[string]bool)
	for _, dir := range dirs {
		if !excluded[dir] {
			if pkg, ok := d.readPackageJSON(dir); ok {
				workspacePackages[dir] = pkg
			}
		}
	}
	for _, dir := range dirs {
		if excluded[dir] {
			continue
		}
		if len(d.report.Apps) >= maxApps {
			d.step(StepWarn, "Stopped after %d apps; add the rest to offload.yml.", maxApps)
			break
		}
		if nx {
			if app, ok, isLibrary := d.detectNxProject(dir, packageManager, runner); ok {
				d.addApp(app)
				found++
				continue
			} else if isLibrary {
				libraries++
				continue
			}
		}
		app, ok := d.detectNodeApp(dir, ".")
		if !ok {
			if d.files.isFile(join(dir, "package.json")) {
				libraries++
			}
			continue
		}
		if turbo {
			d.useTurbo(&app, dir, packageManager, runner)
		}
		d.addApp(app)
		appDirs[dir] = true
		found++
	}
	// Turborepo and Nx build the libraries an app depends on themselves.
	if !turbo && !nx {
		d.libraryBuilds(workspacePackages, appDirs, packageManager, runner)
	}
	if libraries > 0 {
		d.step(StepInfo, "Skipped %d workspace package(s) without a dev or start script (libraries and tooling).", libraries)
	}
	if found == 0 {
		d.step(StepWarn, "No workspace package has a dev or start script.")
	}
	return true
}

// buildOutputPattern matches paths in build output folders, which aren't
// synced, such as "./dist/index.js".
var buildOutputPattern = regexp.MustCompile(`(^|["/])(dist|build)/`)

// workspaceDirPattern matches workspace folders that are safe to put in a
// command line.
var workspaceDirPattern = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._/-]*$`)

// importsBuildOutput reports whether a package's code is imported from its
// build output.
func (p *packageJSON) importsBuildOutput() bool {
	return buildOutputPattern.MatchString(p.Main) || buildOutputPattern.MatchString(p.Module) ||
		buildOutputPattern.Match(p.Exports)
}

// libraryBuilds records the commands that build the workspace libraries that
// apps import from build output (directly or through other libraries). Build
// output isn't synced, so the server has to build them before the apps start.
func (d *detector) libraryBuilds(packages map[string]*packageJSON, appDirs map[string]bool, packageManager, runner string) {
	byName := make(map[string]string, len(packages))
	for dir, pkg := range packages {
		if pkg.Name != "" {
			byName[strings.ToLower(pkg.Name)] = dir
		}
	}

	// Find the libraries that apps use, following libraries that use other
	// libraries.
	needed := make(map[string]bool)
	var visit func(pkg *packageJSON)
	visit = func(pkg *packageJSON) {
		for name := range pkg.dependencyNames() {
			dir, ok := byName[name]
			if !ok || appDirs[dir] || needed[dir] {
				continue
			}
			needed[dir] = true
			visit(packages[dir])
		}
	}
	for dir := range appDirs {
		if pkg, ok := packages[dir]; ok {
			visit(pkg)
		}
	}

	// Build dependencies first: a library is built after the libraries it
	// uses.
	var order []string
	done := make(map[string]bool)
	var add func(dir string)
	add = func(dir string) {
		if done[dir] {
			return
		}
		done[dir] = true
		for name := range packages[dir].dependencyNames() {
			if dependency, ok := byName[name]; ok && needed[dependency] {
				add(dependency)
			}
		}
		order = append(order, dir)
	}
	dirs := make([]string, 0, len(needed))
	for dir := range needed {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		add(dir)
	}

	for _, dir := range order {
		pkg := packages[dir]
		if !pkg.importsBuildOutput() || !workspaceDirPattern.MatchString(dir) {
			continue
		}
		var command string
		switch {
		case strings.TrimSpace(pkg.Scripts["build"]) != "":
			command = fmt.Sprintf("(cd %s && %s run build)", dir, runner)
		case d.files.isFile(join(dir, "tsconfig.json")):
			command = fmt.Sprintf("%s tsc -b %s", packageManagerExec(packageManager, runner), dir)
		default:
			d.step(StepWarn, "%s is imported from its build output, which isn't synced, and it has no build script; add its build to offload.yml.", pkg.Name)
			continue
		}
		d.report.Builds = append(d.report.Builds, command)
		d.step(StepFound, "%s is imported from its build output, which isn't synced, so it's built on the server first (%s).", pkg.Name, command)
	}
}

// workspaceToolName returns a display name for a workspace tool.
func workspaceToolName(tool string) string {
	switch tool {
	case "pnpm":
		return "pnpm"
	case "yarn":
		return "Yarn"
	case "bun":
		return "Bun"
	case "lerna":
		return "Lerna"
	default:
		return "npm"
	}
}

// workspacePatterns returns the workspace package patterns and where they
// came from.
func (d *detector) workspacePatterns(root *packageJSON) ([]string, string) {
	if data, ok := d.files.read("pnpm-workspace.yaml"); ok {
		var file struct {
			Packages []string `yaml:"packages"`
		}
		if err := yaml.Unmarshal(data, &file); err != nil {
			d.step(StepWarn, "pnpm-workspace.yaml is not valid YAML: %v", err)
		} else if len(file.Packages) > 0 {
			return file.Packages, "pnpm-workspace.yaml"
		}
	}
	if root != nil && len(root.Workspaces) > 0 {
		var list []string
		if err := json.Unmarshal(root.Workspaces, &list); err == nil && len(list) > 0 {
			return list, "package.json workspaces"
		}
		var object struct {
			Packages []string `json:"packages"`
		}
		if err := json.Unmarshal(root.Workspaces, &object); err == nil && len(object.Packages) > 0 {
			return object.Packages, "package.json workspaces"
		}
	}
	if data, ok := d.files.read("lerna.json"); ok {
		var lerna struct {
			Packages []string `json:"packages"`
		}
		if json.Unmarshal(data, &lerna) == nil {
			if len(lerna.Packages) == 0 {
				lerna.Packages = []string{"packages/*"}
			}
			return lerna.Packages, "lerna.json"
		}
	}
	return nil, ""
}

// environmentPattern matches environment names that a manifest accepts.
var environmentPattern = manifest.EnvironmentPattern

// nxProjectDirs returns the folders with an Nx project.json, as Nx finds
// them, within detection's scan depth.
func (d *detector) nxProjectDirs() []string {
	var dirs []string
	for _, dir := range d.files.glob("**") {
		if d.files.isFile(join(dir, "project.json")) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// nxPlugin is an Nx plugin that infers a project's dev server target from
// its config file.
type nxPlugin struct {
	// configs are the config files that make the plugin add the target.
	configs []string
	// option is the plugin option that names the target, and target its
	// default name.
	option, target     string
	framework, hostArg string
	port               int
}

// nxPlugins are the official Nx plugins that infer dev server targets.
var nxPlugins = map[string]nxPlugin{
	"@nx/vite/plugin":    {configs: []string{"vite.config.ts", "vite.config.mts", "vite.config.js", "vite.config.mjs", "vite.config.cts", "vite.config.cjs"}, option: "serveTargetName", target: "serve", framework: "vite", hostArg: "--host=0.0.0.0", port: 5173},
	"@nx/webpack/plugin": {configs: []string{"webpack.config.js", "webpack.config.ts", "webpack.config.cjs", "webpack.config.mjs"}, option: "serveTargetName", target: "serve", framework: "webpack", hostArg: "--host=0.0.0.0", port: 4200},
	"@nx/rspack/plugin":  {configs: []string{"rspack.config.js", "rspack.config.ts", "rspack.config.cjs", "rspack.config.mjs"}, option: "serveTargetName", target: "serve", framework: "rspack", hostArg: "--host=0.0.0.0", port: 4200},
	"@nx/next/plugin":    {configs: []string{"next.config.js", "next.config.mjs", "next.config.ts", "next.config.cjs"}, option: "devTargetName", target: "dev", framework: "next", hostArg: "--hostname=0.0.0.0", port: 3000},
}

// nxListsPlugins reports whether nx.json lists plugins, which then define
// every inferred target.
func (d *detector) nxListsPlugins() bool {
	data, _ := d.files.read("nx.json")
	var file struct {
		Plugins []json.RawMessage `json:"plugins"`
	}
	return json.Unmarshal(data, &file) == nil && len(file.Plugins) > 0
}

// inferredNxTarget returns the dev server target that a plugin listed in
// nx.json adds to the project in dir, if one does.
func (d *detector) inferredNxTarget(dir string) (string, nxPlugin, bool) {
	data, ok := d.files.read("nx.json")
	if !ok {
		return "", nxPlugin{}, false
	}
	var file struct {
		Plugins []json.RawMessage `json:"plugins"`
	}
	if json.Unmarshal(data, &file) != nil {
		return "", nxPlugin{}, false
	}
	for _, raw := range file.Plugins {
		var entry struct {
			Plugin  string         `json:"plugin"`
			Options map[string]any `json:"options"`
		}
		if json.Unmarshal(raw, &entry.Plugin) != nil && json.Unmarshal(raw, &entry) != nil {
			continue
		}
		plugin, known := nxPlugins[entry.Plugin]
		if !known {
			continue
		}
		for _, config := range plugin.configs {
			if d.files.isFile(join(dir, config)) {
				target := plugin.target
				if name, ok := entry.Options[plugin.option].(string); ok && name != "" {
					target = name
				}
				return target, plugin, true
			}
		}
	}
	return "", nxPlugin{}, false
}

// nxProjectJSON holds the project.json fields that detection uses.
type nxProjectJSON struct {
	Name        string `json:"name"`
	ProjectType string `json:"projectType"`
	Targets     map[string]struct {
		Executor             string                     `json:"executor"`
		Options              map[string]any             `json:"options"`
		DependsOn            json.RawMessage            `json:"dependsOn"`
		Configurations       map[string]json.RawMessage `json:"configurations"`
		DefaultConfiguration string                     `json:"defaultConfiguration"`
	} `json:"targets"`
}

// nxExecutors maps Nx serve executors to frameworks and the argument that
// makes their dev server listen on all interfaces inside the container.
var nxExecutors = []struct {
	prefix, framework, hostArg string
	port                       int
}{
	{"@nx/next:", "next", "--hostname=0.0.0.0", 4200},
	{"@nx/remix:", "remix", "--host=0.0.0.0", 4200},
	{"@nx/vite:", "vite", "--host=0.0.0.0", 4200},
	{"@nx/angular:", "angular", "--host=0.0.0.0", 4200},
	{"@angular-devkit/build-angular:", "angular", "--host=0.0.0.0", 4200},
	{"@angular/build:", "angular", "--host=0.0.0.0", 4200},
	{"@nx/webpack:dev-server", "webpack", "--host=0.0.0.0", 4200},
	{"@nx/react:", "react", "--host=0.0.0.0", 4200},
	{"@nx/rspack:", "rspack", "--host=0.0.0.0", 4200},
	{"@nx/expo:", "expo", "", 0},
	{"@nx/react-native:", "react-native", "", 0},
	{"@nx/js:node", "node", "", 3000},
	{"@nx/node:", "node", "", 3000},
}

// detectNxProject detects an Nx application with a serve target. It reports
// whether an app was found and whether the folder is an Nx library.
func (d *detector) detectNxProject(dir, packageManager, runner string) (App, bool, bool) {
	data, ok := d.files.read(join(dir, "project.json"))
	if !ok {
		return App{}, false, false
	}
	var project nxProjectJSON
	if err := json.Unmarshal(data, &project); err != nil {
		d.step(StepWarn, "%s is not valid JSON: %v", join(dir, "project.json"), err)
		return App{}, false, false
	}
	if project.ProjectType == "library" || strings.HasPrefix(dir, "libs/") {
		return App{}, false, true
	}
	if project.Name == "" {
		project.Name = path.Base(dir)
	}

	// Prefer the package.json script when there is one, since it runs
	// exactly what developers run.
	if pkg, ok := d.readPackageJSON(dir); ok {
		for _, name := range devScripts {
			if pkg.Scripts[name] != "" {
				return App{}, false, false
			}
		}
	}

	targetName := ""
	for _, name := range []string{"serve", "dev", "start"} {
		if _, ok := project.Targets[name]; ok {
			targetName = name
			break
		}
	}
	inferred := false
	var plugin nxPlugin
	pluginTarget := false
	if targetName == "" {
		if project.ProjectType != "application" && !strings.HasPrefix(dir, "apps/") {
			return App{}, false, false
		}
		// Nx plugins infer targets from config files (such as next.config.js
		// or vite.config.ts), so they aren't listed in project.json.
		if name, found, ok := d.inferredNxTarget(dir); ok {
			targetName, plugin, pluginTarget = name, found, true
		} else if d.nxListsPlugins() {
			// nx.json lists the plugins that add targets, and none adds a
			// dev server to this project (it's a test or tooling project).
			d.step(StepSkip, "%s: Nx project %s has no serve, dev, or start target.", dir, project.Name)
			return App{}, false, false
		} else {
			targetName, inferred = "serve", true
			for _, name := range []string{"next.config.js", "next.config.mjs", "next.config.ts"} {
				if d.files.isFile(join(dir, name)) {
					targetName = "dev"
				}
			}
		}
	}

	app := App{
		Name:       project.Name,
		Path:       dir,
		Language:   "node",
		WorkingDir: ".",
		InstallDir: ".",
		Confidence: ConfidenceHigh,
		Env:        map[string]string{"HOST": "0.0.0.0", "NX_DAEMON": "false", "NX_NO_CLOUD": "true"},
	}
	target := project.Targets[targetName]
	var hostArg string
	app.Port = 4200
	for _, executor := range nxExecutors {
		if target.Executor != "" && strings.HasPrefix(target.Executor, executor.prefix) {
			if executor.framework == "expo" || executor.framework == "react-native" {
				d.step(StepSkip, "%s: mobile app skipped (it runs on devices, not servers).", dir)
				return App{}, false, false
			}
			app.Framework, hostArg, app.Port = executor.framework, executor.hostArg, executor.port
			break
		}
	}
	if pluginTarget {
		app.Framework, hostArg, app.Port = plugin.framework, plugin.hostArg, plugin.port
	}
	// Nx's dev server executors take --port, which overrides the config.
	if app.Framework != "" && app.Framework != "node" {
		app.portFlag = "--port=%d"
	}
	if port := d.configPort(dir); pluginTarget && port != 0 {
		app.Port = port
		app.Reasons = append(app.Reasons, fmt.Sprintf("port %d from its %s config", app.Port, plugin.framework))
	} else if port, ok := target.Options["port"].(float64); ok && validPort(int(port)) {
		app.Port = int(port)
		app.Reasons = append(app.Reasons, fmt.Sprintf("port %d from the %s target", app.Port, targetName))
	} else if inferred || app.Framework == "" || app.Framework == "node" {
		app.guess(guessPorts, fmt.Sprintf("port %d is a guess (PORT is set to it)", app.Port))
	} else {
		app.Confidence = ConfidenceMedium
		app.Reasons = append(app.Reasons, fmt.Sprintf("Nx's default port %d", app.Port))
	}
	if inferred {
		app.guess(guessScript, fmt.Sprintf("the %q target isn't in project.json, so it's assumed to come from an Nx plugin", targetName))
	} else if pluginTarget {
		app.Reasons = append(app.Reasons, fmt.Sprintf("Nx target %s:%s, added by an Nx plugin from its %s config", project.Name, targetName, plugin.framework))
	} else {
		app.Reasons = append(app.Reasons, fmt.Sprintf("Nx target %s:%s (%s)", project.Name, targetName, target.Executor))
	}
	if app.Framework == "next" {
		app.Env["HOSTNAME"] = "0.0.0.0"
	}
	app.Env["PORT"] = strconv.Itoa(app.Port)

	rootPkg, _ := d.readPackageJSON(".")
	if rootPkg == nil {
		rootPkg = &packageJSON{}
	}
	version, versionSource := d.nodeVersion(".", ".", rootPkg)
	app.Version = strconv.Itoa(version)
	app.Image = fmt.Sprintf("node:%d-bookworm", version)
	if packageManager == "bun" {
		app.Image = "oven/bun:1"
	}
	app.Reasons = append(app.Reasons, fmt.Sprintf("Node.js %d (%s), %s", version, versionSource, packageManager))
	app.Install = runner + " install"
	app.PackageManager = d.packageManager
	app.Command = packageManagerExec(packageManager, runner) + " nx run " + project.Name + ":" + targetName
	app.task = &runnerTask{tool: "nx", exec: packageManagerExec(packageManager, runner), project: project.Name, task: targetName}
	if !inferred {
		app.task.deps, app.task.known = d.nxDependencies(target.DependsOn, targetName, target.Executor)
	}
	if hostArg != "" {
		app.Command += " " + hostArg
	}
	// A target's configurations (such as development and production) become
	// the project's environments, which developers choose when they start.
	if len(target.Configurations) > 0 {
		for name := range target.Configurations {
			if environmentPattern.MatchString(name) {
				app.Environments = append(app.Environments, name)
			}
		}
		sort.Strings(app.Environments)
		if def := target.DefaultConfiguration; def != "" && slices.Contains(app.Environments, def) {
			app.Environments = append([]string{def}, slices.DeleteFunc(app.Environments, func(name string) bool { return name == def })...)
		}
		if len(app.Environments) > 0 {
			app.Command += " --configuration=$OFFLOAD_ENVIRONMENT"
		}
	}
	app.dependencies = rootPkg.dependencyNames()
	return app, true, false
}

// useTurbo makes a workspace app run through Turborepo, so that the tasks it
// depends on (such as building internal packages) run first.
func (d *detector) useTurbo(app *App, dir, packageManager, runner string) {
	pkg, ok := d.readPackageJSON(dir)
	if !ok || pkg.Name == "" || !packageNamePattern.MatchString(pkg.Name) {
		return
	}
	script := ""
	for _, name := range devScripts {
		if pkg.Scripts[name] != "" {
			script = name
			break
		}
	}
	// Turborepo only runs tasks that turbo.json defines.
	if !d.turboDefines(pkg.Name, script) {
		app.Reasons = append(app.Reasons, fmt.Sprintf("runs its %q script directly, since turbo.json doesn't define that task", script))
		return
	}
	// Keep any host arguments that were added to the script, passing them
	// through to the package's own command.
	_, extra, _ := strings.Cut(app.Command, " run "+script)
	extra = strings.TrimSpace(extra)
	if extra == "--" || strings.HasPrefix(extra, "-- ") {
		extra = strings.TrimSpace(strings.TrimPrefix(extra, "--"))
	}
	// Turborepo 2 runs tasks in strict environment mode, which hides
	// variables that turbo.json doesn't declare (such as the DATABASE_URL
	// that points at the project's database). Loose mode passes the
	// service's environment through as it's set in offload.yml.
	app.Command = packageManagerExec(packageManager, runner) + " turbo run " + script + " --filter=" + pkg.Name + " --env-mode=loose"
	app.task = &runnerTask{tool: "turbo", exec: packageManagerExec(packageManager, runner), project: pkg.Name, task: script}
	// A package's own turbo.json can change its tasks, so only the root's
	// are trusted.
	if !d.files.isFile(join(dir, "turbo.json")) {
		app.task.deps, app.task.known = d.turboDependencies(pkg.Name, script)
	}
	if extra != "" {
		app.Command += " -- " + extra
	}
	app.WorkingDir = "."
	app.Env["TURBO_TELEMETRY_DISABLED"] = "1"
	app.Env["TURBO_UI"] = "false"
	app.Reasons = append(app.Reasons, "runs through Turborepo so that the tasks it depends on run first, with its environment passed through (--env-mode=loose)")
}

// packageNamePattern matches npm package names that are safe to put in a
// command line.
var packageNamePattern = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._~-]*/)?[a-z0-9][a-z0-9._~-]*$`)

// packageManagerExec returns the command prefix that runs a binary installed
// in node_modules.
func packageManagerExec(packageManager, runner string) string {
	switch packageManager {
	case "pnpm":
		return runner + " exec"
	case "yarn":
		return runner
	case "bun":
		return "bun x"
	default:
		return "npx --no-install"
	}
}

// turboDefines indicates whether turbo.json defines a task for a package,
// either for all packages ("dev") or for this one ("web#dev").
func (d *detector) turboDefines(packageName, task string) bool {
	data, ok := d.files.read("turbo.json")
	if !ok {
		return false
	}
	var config struct {
		Tasks    map[string]json.RawMessage `json:"tasks"`
		Pipeline map[string]json.RawMessage `json:"pipeline"`
	}
	if json.Unmarshal(stripJSONComments(data), &config) != nil {
		return false
	}
	for _, tasks := range []map[string]json.RawMessage{config.Tasks, config.Pipeline} {
		if _, ok := tasks[task]; ok {
			return true
		}
		if _, ok := tasks[packageName+"#"+task]; ok {
			return true
		}
	}
	return false
}
