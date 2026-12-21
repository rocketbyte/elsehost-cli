// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// defaultNodeVersion is the Node.js major version used when a project doesn't
// specify one. It should be the current active LTS release.
const defaultNodeVersion = 22

// packageJSON holds the package.json fields that detection uses.
type packageJSON struct {
	Name            string            `json:"name"`
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
	Engines         struct {
		Node string `json:"node"`
	} `json:"engines"`
	PackageManager string          `json:"packageManager"`
	Workspaces     json.RawMessage `json:"workspaces"`
	// Main, Module, and Exports are where a library's code is imported from.
	Main    string          `json:"main"`
	Module  string          `json:"module"`
	Exports json.RawMessage `json:"exports"`
}

// readPackageJSON parses dir/package.json.
func (d *detector) readPackageJSON(dir string) (*packageJSON, bool) {
	data, ok := d.files.read(join(dir, "package.json"))
	if !ok {
		return nil, false
	}
	var pkg packageJSON
	if err := json.Unmarshal(data, &pkg); err != nil {
		d.step(StepWarn, "%s is not valid JSON: %v", join(dir, "package.json"), err)
		return nil, false
	}
	return &pkg, true
}

// dependencyNames returns all dependency names in lowercase.
func (p *packageJSON) dependencyNames() map[string]bool {
	names := make(map[string]bool, len(p.Dependencies)+len(p.DevDependencies))
	for name := range p.Dependencies {
		names[strings.ToLower(name)] = true
	}
	for name := range p.DevDependencies {
		names[strings.ToLower(name)] = true
	}
	return names
}

// nodeFramework describes how to run a JavaScript framework.
type nodeFramework struct {
	// id is the framework's identifier.
	id string
	// name is the framework's display name.
	name string
	// port is the dev server's default port.
	port int
	// binaries are the command names whose invocation can take hostArgs.
	binaries []string
	// hostArgs make the dev server listen on all interfaces inside the
	// container, which is required for published ports to reach it. Ports
	// are still only published on the server's loopback interface.
	hostArgs string
	// server indicates a server framework whose host binding is chosen in
	// application code, so the port is a guess.
	server bool
	// unsupported explains why the framework can't run on a server.
	unsupported string
}

// nodeFrameworks are checked in order; the first matching dependency wins.
// Meta-frameworks come before the tools they build on (such as Vite).
var nodeFrameworks = []struct {
	dependency string
	framework  nodeFramework
}{
	{"electron", nodeFramework{id: "electron", name: "Electron", unsupported: "desktop apps need a display and can't run on a server"}},
	{"react-native", nodeFramework{id: "react-native", name: "React Native", unsupported: "mobile apps run on devices, not servers"}},
	{"expo", nodeFramework{id: "expo", name: "Expo", unsupported: "mobile apps run on devices, not servers"}},
	{"next", nodeFramework{id: "next", name: "Next.js", port: 3000, binaries: []string{"next"}, hostArgs: "-H 0.0.0.0"}},
	{"nuxt", nodeFramework{id: "nuxt", name: "Nuxt", port: 3000, binaries: []string{"nuxt", "nuxi"}, hostArgs: "--host 0.0.0.0"}},
	{"@react-router/dev", nodeFramework{id: "react-router", name: "React Router", port: 5173, binaries: []string{"react-router"}, hostArgs: "--host 0.0.0.0"}},
	{"@remix-run/dev", nodeFramework{id: "remix", name: "Remix", port: 5173, binaries: []string{"remix", "vite"}, hostArgs: "--host 0.0.0.0"}},
	{"astro", nodeFramework{id: "astro", name: "Astro", port: 4321, binaries: []string{"astro"}, hostArgs: "--host 0.0.0.0"}},
	{"@sveltejs/kit", nodeFramework{id: "sveltekit", name: "SvelteKit", port: 5173, binaries: []string{"vite"}, hostArgs: "--host 0.0.0.0"}},
	{"@angular/core", nodeFramework{id: "angular", name: "Angular", port: 4200, binaries: []string{"ng"}, hostArgs: "--host 0.0.0.0"}},
	{"gatsby", nodeFramework{id: "gatsby", name: "Gatsby", port: 8000, binaries: []string{"gatsby"}, hostArgs: "-H 0.0.0.0"}},
	{"react-scripts", nodeFramework{id: "create-react-app", name: "Create React App", port: 3000}},
	{"@nestjs/core", nodeFramework{id: "nestjs", name: "NestJS", port: 3000, server: true}},
	{"vite", nodeFramework{id: "vite", name: "Vite", port: 5173, binaries: []string{"vite"}, hostArgs: "--host 0.0.0.0"}},
	{"fastify", nodeFramework{id: "fastify", name: "Fastify", port: 3000, server: true}},
	{"hono", nodeFramework{id: "hono", name: "Hono", port: 3000, server: true}},
	{"koa", nodeFramework{id: "koa", name: "Koa", port: 3000, server: true}},
	{"express", nodeFramework{id: "express", name: "Express", port: 3000, server: true}},
}

// devScripts are the package.json scripts that start an app for development,
// in order of preference.
var devScripts = []string{"dev", "develop", "start:dev", "serve", "start"}

var (
	// scriptPortPattern finds an explicit port in a script.
	scriptPortPattern = regexp.MustCompile(`(?:--port[= ]|-p[= ]?|PORT=)(\d{2,5})\b`)
	// configPortPattern finds a port in a framework config file.
	configPortPattern = regexp.MustCompile(`\bport\s*[:=]\s*(\d{2,5})\b`)
	// watchOnlyPattern matches scripts that only rebuild a library.
	watchOnlyPattern = regexp.MustCompile(`^(tsc|tsup|rollup|esbuild|unbuild|babel|swc|vite build|microbundle|pkgroll|bunchee|tsdown)\b`)
	// versionNumberPattern finds the first version number in a constraint.
	versionNumberPattern = regexp.MustCompile(`(\d+)(?:\.(\d+))?`)
)

// detectNodeApp detects a Node.js app in dir. installDir is the folder whose
// dependencies cover the app (the workspace root in monorepos).
func (d *detector) detectNodeApp(dir, installDir string) (App, bool) {
	pkg, ok := d.readPackageJSON(dir)
	if !ok {
		return App{}, false
	}
	where := join(dir, "package.json")
	deps := pkg.dependencyNames()
	d.addPrismaDependencies(dir, deps)

	// Find the framework.
	var framework *nodeFramework
	for _, candidate := range nodeFrameworks {
		if deps[candidate.dependency] {
			f := candidate.framework
			framework = &f
			break
		}
	}
	if framework != nil && framework.unsupported != "" {
		d.step(StepSkip, "%s: %s app skipped (%s).", dir, framework.name, framework.unsupported)
		return App{}, false
	}

	// Find the development script.
	var scriptName, script string
	for _, name := range devScripts {
		if value := strings.TrimSpace(pkg.Scripts[name]); value != "" {
			scriptName, script = name, value
			break
		}
	}
	if scriptName == "" {
		if framework != nil {
			d.step(StepSkip, "%s: uses %s but has no dev or start script, so there's nothing to run.", where, framework.name)
		}
		return App{}, false
	}
	if framework == nil && watchOnlyPattern.MatchString(stripEnvAssignments(script)) {
		d.step(StepSkip, "%s: library (its %q script only rebuilds code), not an app.", dir, scriptName)
		return App{}, false
	}

	packageManager, packageManagerVersion := d.nodePackageManager(installDir)
	version, versionSource := d.nodeVersion(dir, installDir, pkg)
	app := App{
		Name:         pkg.Name,
		Path:         dir,
		Language:     "node",
		Version:      strconv.Itoa(version),
		InstallDir:   installDir,
		Confidence:   ConfidenceHigh,
		Env:          map[string]string{"HOST": "0.0.0.0"},
		dependencies: deps,
	}
	if app.Name == "" || strings.HasPrefix(app.Name, "@") && !strings.Contains(app.Name, "/") {
		app.Name = d.appNameFor(dir)
	} else if i := strings.LastIndex(app.Name, "/"); i >= 0 {
		app.Name = app.Name[i+1:]
	}
	if framework != nil {
		app.Framework = framework.id
		app.Reasons = append(app.Reasons, fmt.Sprintf("%s (from the %q dependency)", framework.name, frameworkDependency(framework.id)))
	}
	app.Reasons = append(app.Reasons, fmt.Sprintf("Node.js %d (%s), %s", version, versionSource, packageManager))

	// Choose the image and commands.
	if packageManager == "bun" {
		app.Image = "oven/bun:1"
	} else {
		app.Image = fmt.Sprintf("node:%d-bookworm", version)
	}
	runner := packageManagerRunner(packageManager)
	app.PackageManager = packageManagerSpec(packageManager, packageManagerVersion)
	app.Install = runner + " install"
	if packageManager == "npm" {
		app.Install = "npm install --no-audit --no-fund"
	}

	// Make the dev server reachable from outside its container when the
	// script runs the framework's own command directly.
	var extraArgs string
	if framework != nil && framework.hostArgs != "" && isSimpleCommand(script) && invokesBinary(script, framework.binaries) &&
		!strings.Contains(script, "--host") && !strings.Contains(script, " -H ") && !strings.Contains(script, "--hostname") {
		extraArgs = framework.hostArgs
	}
	app.Command = runScript(packageManager, runner, scriptName, extraArgs)
	if framework != nil && framework.id == "next" {
		app.Env["HOSTNAME"] = "0.0.0.0"
	}
	if framework != nil && framework.hostArgs != "" && extraArgs == "" && !strings.Contains(script, "--host") &&
		!strings.Contains(script, " -H ") && !strings.Contains(script, "--hostname") {
		app.guess(guessScript, fmt.Sprintf("the %q script isn't a plain %s command, so it may only listen on localhost inside its container", scriptName, framework.name))
	}

	// Find the port.
	switch {
	case scriptPortPattern.MatchString(script):
		app.Port = atoi(scriptPortPattern.FindStringSubmatch(script)[1])
		app.Reasons = append(app.Reasons, fmt.Sprintf("port %d from the %q script", app.Port, scriptName))
	case d.configPort(dir) != 0:
		app.Port = d.configPort(dir)
		app.Reasons = append(app.Reasons, fmt.Sprintf("port %d from the framework config", app.Port))
	case d.dotEnvPort(dir) != 0:
		app.Port = d.dotEnvPort(dir)
		app.Reasons = append(app.Reasons, fmt.Sprintf("port %d from PORT in .env", app.Port))
	case framework != nil && !framework.server:
		app.Port = framework.port
		app.Confidence = minConfidence(app.Confidence, ConfidenceMedium)
		app.Reasons = append(app.Reasons, fmt.Sprintf("%s's default port %d", framework.name, app.Port))
	case framework != nil:
		app.Port = framework.port
		app.guess(guessPorts, fmt.Sprintf("port %d is a guess; %s apps choose their port in code (PORT is set to it)", app.Port, framework.name))
	default:
		app.Port = 3000
		app.guess(guessPorts, "port 3000 is a guess (PORT is set to it)")
	}
	app.Env["PORT"] = strconv.Itoa(app.Port)
	if framework != nil && framework.id == "fastify" {
		app.Reasons = append(app.Reasons, "Fastify listens on localhost by default; listen on process.env.HOST (set to 0.0.0.0)")
	}
	return app, true
}

// frameworkDependency returns the dependency that identifies a framework.
func frameworkDependency(id string) string {
	for _, candidate := range nodeFrameworks {
		if candidate.framework.id == id {
			return candidate.dependency
		}
	}
	return id
}

// nodePackageManager determines the package manager (and pinned version, if
// any) for the workspace or app rooted at dir.
func (d *detector) nodePackageManager(dir string) (string, string) {
	if pkg, ok := d.readPackageJSON(dir); ok && pkg.PackageManager != "" {
		name, version, _ := strings.Cut(pkg.PackageManager, "@")
		version, _, _ = strings.Cut(version, "+")
		switch name {
		case "npm", "pnpm", "yarn", "bun":
			if !regexp.MustCompile(`^[0-9A-Za-z.\-]*$`).MatchString(version) {
				version = ""
			}
			return name, version
		}
	}
	switch {
	case d.files.isFile(join(dir, "pnpm-lock.yaml")):
		return "pnpm", ""
	case d.files.isFile(join(dir, "bun.lockb")) || d.files.isFile(join(dir, "bun.lock")):
		return "bun", ""
	case d.files.isFile(join(dir, "yarn.lock")):
		return "yarn", ""
	default:
		return "npm", ""
	}
}

// packageManagerRunner returns the command that runs a package manager. The
// container entrypoint puts pnpm and Yarn on the PATH (see
// packageManagerSpec), so tools that call them by name, such as Turborepo,
// work too.
func packageManagerRunner(packageManager string) string {
	switch packageManager {
	case "pnpm", "yarn", "bun":
		return packageManager
	default:
		return "npm"
	}
}

// packageManagerSpec returns the package manager that the entrypoint should
// provide ("pnpm" or "pnpm@9.15.0"), or "" if the image already has it.
func packageManagerSpec(packageManager, version string) string {
	switch packageManager {
	case "pnpm", "yarn":
		if version != "" {
			return packageManager + "@" + version
		}
		return packageManager
	}
	return ""
}

// runScript returns the command that runs a package.json script with extra
// arguments. npm needs "--" before script arguments; the others don't, and
// passing it to them would hand a literal "--" to the script.
func runScript(packageManager, runner, script, extraArgs string) string {
	command := runner + " run " + script
	if extraArgs == "" {
		return command
	}
	if packageManager == "npm" {
		return command + " -- " + extraArgs
	}
	return command + " " + extraArgs
}

// nodeVersion determines the Node.js major version for an app.
func (d *detector) nodeVersion(dir, installDir string, pkg *packageJSON) (int, string) {
	for _, base := range uniqueDirs(dir, installDir) {
		for _, file := range []string{".nvmrc", ".node-version"} {
			if major := parseMajor(d.files.readString(join(base, file))); major != 0 {
				return clampNode(major), join(base, file)
			}
		}
		if major := toolVersion(d.files.readString(join(base, ".tool-versions")), "nodejs"); major != 0 {
			return clampNode(major), join(base, ".tool-versions")
		}
	}
	if constraint := strings.TrimSpace(pkg.Engines.Node); constraint != "" {
		if major := parseMajor(constraint); major != 0 {
			// For open-ended constraints such as ">=18", prefer the default
			// LTS release when it satisfies them.
			if strings.HasPrefix(constraint, ">") && major < defaultNodeVersion {
				return defaultNodeVersion, "engines.node allows the current LTS"
			}
			return clampNode(major), "engines.node"
		}
	}
	return defaultNodeVersion, "default LTS"
}

// clampNode keeps a Node.js major version within a supported range.
func clampNode(major int) int {
	if major < 18 || major > 30 {
		return defaultNodeVersion
	}
	return major
}

// configPort reads a dev server port from common framework config files.
func (d *detector) configPort(dir string) int {
	for _, name := range []string{"vite.config.ts", "vite.config.js", "vite.config.mts", "vite.config.mjs", "nuxt.config.ts", "astro.config.mjs"} {
		if match := configPortPattern.FindStringSubmatch(d.files.readString(join(dir, name))); match != nil {
			if port := atoi(match[1]); validPort(port) {
				return port
			}
		}
	}
	if match := regexp.MustCompile(`"port"\s*:\s*(\d{2,5})`).FindStringSubmatch(d.files.readString(join(dir, "angular.json"))); match != nil {
		if port := atoi(match[1]); validPort(port) {
			return port
		}
	}
	return 0
}

// dotEnvPort reads PORT from dir/.env.
func (d *detector) dotEnvPort(dir string) int {
	values := parseDotEnv(d.files.readString(join(dir, ".env")))
	if port := atoi(values["PORT"]); validPort(port) {
		return port
	}
	return 0
}

// stripEnvAssignments removes leading VAR=value assignments and "cross-env"
// from a script so that the actual command can be examined.
func stripEnvAssignments(script string) string {
	fields := strings.Fields(script)
	for len(fields) > 0 && (strings.Contains(fields[0], "=") && !strings.HasPrefix(fields[0], "-") || fields[0] == "cross-env") {
		fields = fields[1:]
	}
	return strings.Join(fields, " ")
}

// isSimpleCommand indicates whether a script is a single command that extra
// arguments can safely be appended to.
func isSimpleCommand(script string) bool {
	return !strings.ContainsAny(script, "&|;<>`$(") && !strings.Contains(script, "concurrently") &&
		!strings.Contains(script, "npm-run-all") && !strings.Contains(script, "run-p") && !strings.Contains(script, "turbo")
}

// invokesBinary indicates whether a script runs one of the given commands.
func invokesBinary(script string, binaries []string) bool {
	fields := strings.Fields(stripEnvAssignments(script))
	if len(fields) == 0 {
		return false
	}
	for _, binary := range binaries {
		if fields[0] == binary {
			return true
		}
	}
	return false
}

// parseMajor extracts the first major version number from text such as
// "v20.11.0", "^18", or ">=20".
func parseMajor(text string) int {
	match := versionNumberPattern.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil {
		return 0
	}
	return atoi(match[1])
}

// parseMajorMinor extracts "major.minor" from text, or "" if absent.
func parseMajorMinor(text string) string {
	match := versionNumberPattern.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil || match[2] == "" {
		return ""
	}
	return match[1] + "." + match[2]
}

// toolVersion reads a tool's major version from .tool-versions (asdf/mise).
func toolVersion(content, tool string) int {
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == tool {
			return parseMajor(fields[1])
		}
	}
	return 0
}

// uniqueDirs returns its arguments without duplicates, in order.
func uniqueDirs(dirs ...string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, dir := range dirs {
		if dir != "" && !seen[dir] {
			seen[dir] = true
			out = append(out, dir)
		}
	}
	return out
}

// atoi parses a non-negative integer, returning zero on failure.
func atoi(text string) int {
	value, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || value < 0 {
		return 0
	}
	return value
}

// validPort indicates whether a port number is usable.
func validPort(port int) bool {
	return port >= 1 && port <= 65535
}

// minConfidence returns the lower of two confidence levels.
func minConfidence(a, b Confidence) Confidence {
	rank := map[Confidence]int{ConfidenceLow: 0, ConfidenceMedium: 1, ConfidenceHigh: 2}
	if rank[a] < rank[b] {
		return a
	}
	return b
}

// prismaProviderPattern finds the datasource provider in a Prisma schema.
var prismaProviderPattern = regexp.MustCompile(`(?s)datasource\s+\w+\s*\{[^}]*provider\s*=\s*"(\w+)"`)

// addPrismaDependencies records the database a Prisma schema uses, since
// Prisma apps don't depend on a database driver directly.
func (d *detector) addPrismaDependencies(dir string, deps map[string]bool) {
	for _, file := range []string{"prisma/schema.prisma", "schema.prisma"} {
		if match := prismaProviderPattern.FindStringSubmatch(d.files.readString(join(dir, file))); match != nil {
			switch match[1] {
			case "postgresql", "postgres", "cockroachdb":
				deps["pg"] = true
			case "mysql":
				deps["mysql2"] = true
			case "mongodb":
				deps["mongodb"] = true
			}
			return
		}
	}
}
