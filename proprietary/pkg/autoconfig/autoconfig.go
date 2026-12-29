// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package autoconfig generates session-format project files from Docker
// Compose projects. The generated file syncs the project directory to a server
// over SSH, runs the Compose project there with the project's lifecycle hooks,
// and forwards every published TCP port back to the local machine.
package autoconfig

import (
	"errors"
	"fmt"
	"net"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/compose"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/remote"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/share"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/stack"
)

const (
	// DefaultRemoteRoot is the server directory under which projects are
	// placed. The tilde is expanded by the server's shell and by Offload's SSH
	// transport.
	DefaultRemoteRoot = "~/offload"
	// syncSessionName is the name of the generated synchronization session.
	syncSessionName = "code"
)

// DefaultIgnores are paths that are never worth syncing to a server: installed
// dependencies (which must be built for the server's platform anyway), build
// output, caches, and Offload's own lock file. Patterns without a leading
// slash match at any depth.
var DefaultIgnores = []string{
	"node_modules",
	".venv",
	"venv",
	"__pycache__",
	"*.pyc",
	".pytest_cache",
	".mypy_cache",
	"dist",
	"build",
	// TypeScript's build cache describes build output, which isn't synced.
	"*.tsbuildinfo",
	".next",
	".nuxt",
	".svelte-kit",
	".turbo",
	".parcel-cache",
	"coverage",
	".DS_Store",
	"elsehost.yaml.lock",
	"elsehost.yml.lock",
	"offload.yml.lock",
}

// Options configure plan generation.
type Options struct {
	// Server is the SSH destination, normally a host alias from ~/.ssh/config
	// or a user@host pair.
	Server string
	// ProjectDirectory is the absolute path to the local project directory.
	ProjectDirectory string
	// ComposeFile is the Compose file path relative to ProjectDirectory, in
	// POSIX form (such as "compose.yaml" or ".elsehost/compose.yaml").
	ComposeFile string
	// ProjectName is the name used for the remote directory and the Compose
	// project. If empty, it's derived from the project directory name.
	ProjectName string
	// RemoteRoot is the server directory that holds projects. If empty,
	// DefaultRemoteRoot is used.
	RemoteRoot string
	// ExtraIgnores are additional sync ignore patterns.
	ExtraIgnores []string
	// ProjectRoot is the project directory relative to the folder that holds
	// the session file, in POSIX form: "." (the default) when the session
	// file is at the project root, or ".." when it's in .offload. The
	// project runner resolves paths and runs local commands from the
	// session file's folder.
	ProjectRoot string
	// Hooks are the project's lifecycle hooks.
	Hooks []stack.HookStep
	// Generated are paths, relative to the project, that are recreated
	// locally on every start. They're removed on the server before syncing,
	// since a new sync session would otherwise copy stale server copies
	// (such as files that are no longer generated) back to this computer.
	Generated []string
	// Setup is a script, relative to the project, that runs on the server
	// once the project is synced and before its services start, such as
	// one that installs the tools they need.
	Setup string
	// StopScript is a script, relative to the project, that stops the
	// services on the server. If empty, "docker compose down" does.
	StopScript string
	// Start, if set, are the Compose services to start (with what they
	// depend on); otherwise every service starts.
	Start []string
	// Stop are services that are stopped on start, because they aren't
	// chosen.
	Stop []string
	// Variables are shell assignments (NAME=value, with safe values) for
	// the Compose commands, which pass the developer's choices to the
	// Compose file.
	Variables []string
	// Secrets is a folder, relative to the server's home folder, that's
	// removed when the project stops (such as registry logins).
	Secrets string
}

// Forward is a port forward from the local machine to the server.
type Forward struct {
	// Name is the forwarding session name.
	Name string
	// Service is the Compose service that publishes the port.
	Service string
	// LocalPort is the port to listen on locally.
	LocalPort uint16
	// RemoteHost is the server address that the port is published on.
	RemoteHost string
	// RemotePort is the published port on the server.
	RemotePort uint16
}

// Source returns the forwarding source URL.
func (f Forward) Source() string {
	return "tcp:" + net.JoinHostPort("localhost", strconv.Itoa(int(f.LocalPort)))
}

// Destination returns the forwarding destination URL for the given server.
func (f Forward) Destination(server string) string {
	return server + ":tcp:" + net.JoinHostPort(f.RemoteHost, strconv.Itoa(int(f.RemotePort)))
}

// Plan describes everything needed to run a project remotely.
type Plan struct {
	// Server is the SSH destination.
	Server string
	// ProjectName is the Compose project name and remote directory name.
	ProjectName string
	// RemoteDirectory is the project directory on the server.
	RemoteDirectory string
	// ComposeFile is the Compose file name, relative to the project directory.
	ComposeFile string
	// Ignores are the sync ignore patterns.
	Ignores []string
	// Forwards are the port forwards, sorted by local port.
	Forwards []Forward
	// Warnings describe things the user should know or fix.
	Warnings []string
	// ProjectRoot is the project directory relative to the session file.
	ProjectRoot string
	// Hooks are the project's lifecycle hooks.
	Hooks []stack.HookStep
	// Generated are paths, relative to the project, that are recreated
	// locally on every start. They're removed on the server before syncing,
	// since a new sync session would otherwise copy stale server copies
	// (such as files that are no longer generated) back to this computer.
	Generated []string
	// Setup is a script, relative to the project, that runs on the server
	// once the project is synced and before its services start, such as
	// one that installs the tools they need.
	Setup string
	// StopScript stops the services on the server (see Options).
	StopScript string
	// Start, Stop, and Variables apply the developer's choice of what
	// runs (see Options).
	Start     []string
	Stop      []string
	Variables []string
	// Secrets is removed from the server when the project stops.
	Secrets string
}

// ManagedMarker marked project files that earlier versions of "offload up"
// generated from detection and kept up to date. Such files are replaced by
// a manifest.
const ManagedMarker = "# offload:managed"

// IsManaged indicates whether project file content carries ManagedMarker.
func IsManaged(content []byte) bool {
	for _, line := range strings.SplitN(string(content), "\n", 8) {
		if strings.TrimSpace(line) == ManagedMarker {
			return true
		}
	}
	return false
}

var (
	// serverPattern restricts SSH destinations to host aliases, host names,
	// and IP addresses with an optional user. This keeps the destination safe
	// to embed in shell commands and Offload URLs.
	serverPattern = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*@)?[A-Za-z0-9][A-Za-z0-9._-]*$`)
	// composeFilePattern matches Compose file paths that are safe to put in
	// a remote shell command.
	composeFilePattern = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._/-]*$`)
	// projectNamePattern matches valid Compose project names.
	projectNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	// remoteRootPattern restricts the remote root to simple paths that are
	// safe to embed in shell commands.
	remoteRootPattern = regexp.MustCompile(`^(~|~/[A-Za-z0-9._/-]*|/[A-Za-z0-9._/-]*)$`)
	// scriptPathPattern matches generated hook script paths, which are
	// embedded in remote shell commands.
	scriptPathPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
)

// SanitizeProjectName converts a directory name into a valid Compose project
// name by lowercasing it and replacing unsupported characters with dashes.
func SanitizeProjectName(name string) string {
	var builder strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			builder.WriteRune(r)
		} else {
			builder.WriteByte('-')
		}
	}
	result := strings.TrimLeft(builder.String(), "_-")
	result = strings.TrimRight(result, "-")
	if result == "" {
		return "project"
	}
	return result
}

// sessionName converts arbitrary text into a valid Offload session name, which
// must start with a letter and contain only letters, digits, and dashes.
func sessionName(text string) string {
	var builder strings.Builder
	for _, r := range strings.ToLower(text) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			builder.WriteRune(r)
		} else {
			builder.WriteByte('-')
		}
	}
	result := strings.Trim(builder.String(), "-")
	if result == "" || result[0] < 'a' || result[0] > 'z' {
		result = "svc-" + result
	}
	return result
}

// NewPlan builds a plan for running the Compose project remotely.
func NewPlan(project *compose.Project, options Options) (*Plan, error) {
	// Validate options.
	if !serverPattern.MatchString(options.Server) {
		return nil, fmt.Errorf("invalid server %q: use an SSH host alias or user@host", options.Server)
	}
	if remote.IsLocal(options.Server) && !remote.LocalSupported() {
		return nil, errors.New("this computer can only run projects on macOS and Linux; on Windows, run them on a server")
	}
	if options.ProjectDirectory == "" || !filepath.IsAbs(options.ProjectDirectory) {
		return nil, errors.New("project directory must be an absolute path")
	}
	if !composeFilePattern.MatchString(options.ComposeFile) || path.Clean(options.ComposeFile) != options.ComposeFile ||
		strings.HasPrefix(options.ComposeFile, "../") {
		return nil, fmt.Errorf("unsupported Compose file path %q: use a path inside the project directory, "+
			"with letters, digits, dots, dashes, underscores, and slashes", options.ComposeFile)
	}
	name := options.ProjectName
	if name == "" {
		name = SanitizeProjectName(filepath.Base(options.ProjectDirectory))
	} else if !projectNamePattern.MatchString(name) {
		return nil, fmt.Errorf("invalid project name %q: use lowercase letters, digits, dashes, and underscores", name)
	}
	remoteRoot := options.RemoteRoot
	if remoteRoot == "" {
		remoteRoot = DefaultRemoteRoot
	} else if !remoteRootPattern.MatchString(remoteRoot) {
		return nil, fmt.Errorf("invalid remote root %q", remoteRoot)
	}

	projectRoot := options.ProjectRoot
	if projectRoot == "" {
		projectRoot = "."
	} else if projectRoot != "." && projectRoot != ".." {
		return nil, fmt.Errorf("unsupported project root %q", projectRoot)
	}
	for _, hook := range options.Hooks {
		if !hook.Local && !scriptPathPattern.MatchString(hook.Script) {
			return nil, fmt.Errorf("unsupported hook script path %q", hook.Script)
		}
	}
	for _, path := range options.Generated {
		if !scriptPathPattern.MatchString(path) || strings.HasPrefix(path, "/") || strings.HasPrefix(path, "-") ||
			slices.Contains(strings.Split(path, "/"), "..") {
			return nil, fmt.Errorf("unsupported generated path %q", path)
		}
	}

	for _, script := range []string{options.Setup, options.StopScript} {
		if script != "" && (!scriptPathPattern.MatchString(script) || strings.HasPrefix(script, "/") ||
			strings.HasPrefix(script, "-") || slices.Contains(strings.Split(script, "/"), "..")) {
			return nil, fmt.Errorf("unsupported script path %q", script)
		}
	}

	for _, service := range append(append([]string{}, options.Start...), options.Stop...) {
		if !serviceNamePattern.MatchString(service) {
			return nil, fmt.Errorf("unsupported service name %q", service)
		}
	}
	for _, variable := range options.Variables {
		if !variablePattern.MatchString(variable) {
			return nil, fmt.Errorf("unsupported variable %q", variable)
		}
	}

	if options.Secrets != "" && !secretsPattern.MatchString(options.Secrets) {
		return nil, fmt.Errorf("unsupported secrets folder %q", options.Secrets)
	}

	plan := &Plan{
		Start:           options.Start,
		Stop:            options.Stop,
		Variables:       options.Variables,
		Secrets:         options.Secrets,
		Server:          options.Server,
		ProjectName:     name,
		RemoteDirectory: strings.TrimRight(remoteRoot, "/") + "/" + name,
		ComposeFile:     options.ComposeFile,
		ProjectRoot:     projectRoot,
		Hooks:           options.Hooks,
		Generated:       options.Generated,
		Setup:           options.Setup,
		StopScript:      options.StopScript,
	}

	// Compute ignores: the defaults plus any named volumes that are mounted
	// over part of a bind-mounted project directory (the usual node_modules
	// volume pattern), since their content lives only on the server.
	ignores := append([]string(nil), DefaultIgnores...)
	seenIgnores := make(map[string]bool, len(ignores))
	for _, ignore := range ignores {
		seenIgnores[ignore] = true
	}
	for _, ignore := range options.ExtraIgnores {
		if !seenIgnores[ignore] {
			seenIgnores[ignore] = true
			ignores = append(ignores, ignore)
		}
	}
	composeDirectory := filepath.Join(options.ProjectDirectory, filepath.FromSlash(path.Dir(options.ComposeFile)))
	var projectMounted bool
	for _, service := range project.Services {
		for _, bind := range service.Mounts {
			if bind.Type != compose.MountTypeBind || !isProjectRoot(bind.Source, composeDirectory, options.ProjectDirectory) {
				continue
			}
			projectMounted = true
			for _, volume := range service.Mounts {
				if volume.Type != compose.MountTypeVolume {
					continue
				}
				relative, ok := containerSubpath(bind.Target, volume.Target)
				if !ok {
					continue
				}
				pattern := relative
				if strings.Contains(relative, "/") {
					pattern = "/" + relative
				}
				if !seenIgnores[pattern] {
					seenIgnores[pattern] = true
					ignores = append(ignores, pattern)
				}
			}
		}
	}
	plan.Ignores = ignores
	if !projectMounted {
		plan.Warnings = append(plan.Warnings, "No service bind-mounts the project folder (for example \"./:/app\"), "+
			"so saved changes won't reach running containers until they're rebuilt. Add a bind mount to get live reload.")
	}

	// Compute forwards for every TCP port published at a fixed host port.
	usedLocalPorts := make(map[uint16]string)
	for _, service := range project.Services {
		for _, mapping := range service.Ports {
			label := fmt.Sprintf("service %q port %d", service.Name, mapping.Target)
			if mapping.Protocol != "tcp" {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("Skipping %s/%s: only TCP ports can be forwarded.",
					label, mapping.Protocol))
				continue
			}
			if !mapping.IsPublished() {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("Skipping %s: it has no fixed host port. "+
					"Publish it (for example \"127.0.0.1:%d:%d\") to reach it from this computer.",
					label, mapping.Target, mapping.Target))
				continue
			}
			if owner, used := usedLocalPorts[mapping.Published]; used {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("Skipping %s: local port %d is already forwarded for %s.",
					label, mapping.Published, owner))
				continue
			}
			remoteHost := "localhost"
			if mapping.IsAllInterfaces() {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("Service %q publishes port %d on every network interface "+
					"of the server, so other machines can reach it. Use \"127.0.0.1:%d:%d\" to keep it private; "+
					"the forward still works.", service.Name, mapping.Published, mapping.Published, mapping.Target))
			} else {
				remoteHost = mapping.HostIP
			}
			usedLocalPorts[mapping.Published] = fmt.Sprintf("service %q", service.Name)
			plan.Forwards = append(plan.Forwards, Forward{
				Name:       sessionName(fmt.Sprintf("%s-%d", service.Name, mapping.Published)),
				Service:    service.Name,
				LocalPort:  mapping.Published,
				RemoteHost: remoteHost,
				RemotePort: mapping.Published,
			})
		}
	}
	sort.Slice(plan.Forwards, func(i, j int) bool {
		return plan.Forwards[i].LocalPort < plan.Forwards[j].LocalPort
	})
	if len(plan.Forwards) == 0 {
		plan.Warnings = append(plan.Warnings, "No published TCP ports were found, so nothing will be forwarded to localhost.")
	}

	return plan, nil
}

// isProjectRoot indicates whether or not a bind mount source refers to the
// project directory itself.
func isProjectRoot(source, composeDirectory, projectDirectory string) bool {
	if source == "" || strings.HasPrefix(source, "~") {
		return false
	}
	if !filepath.IsAbs(source) {
		// Compose resolves relative paths against the Compose file's folder.
		source = filepath.Join(composeDirectory, filepath.FromSlash(source))
	}
	return filepath.Clean(source) == filepath.Clean(projectDirectory)
}

// containerSubpath returns the path of target relative to root if target is
// strictly inside root. Both are container (POSIX) paths.
func containerSubpath(root, target string) (string, bool) {
	root, target = path.Clean(root), path.Clean(target)
	prefix := strings.TrimRight(root, "/") + "/"
	if !strings.HasPrefix(target, prefix) {
		return "", false
	}
	relative := strings.TrimPrefix(target, prefix)
	return relative, relative != ""
}

// composeCommand returns the docker compose invocation for the plan. The file
// is always named explicitly so that the server uses the same file that the
// plan was generated from, even if the directory holds several Compose files.
func (p *Plan) composeCommand() string {
	return "docker compose -f " + p.ComposeFile
}

var (
	// serviceNamePattern matches Compose service names that are safe in a
	// shell command.
	serviceNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)
	// variablePattern matches a shell assignment with a safe value,
	// optionally single-quoted.
	variablePattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*=(?:[A-Za-z0-9._-]*|'[A-Za-z0-9._ -]*')$`)
	// secretsPattern matches folders that are safe to remove: a dot folder
	// in the home folder, and a project folder in it.
	secretsPattern = regexp.MustCompile(`^\.[a-z][a-z0-9-]*/[a-z0-9][a-z0-9_.-]*$`)
)

// upCommand starts the chosen services, and stops the ones that were
// running but aren't chosen anymore.
func (p *Plan) upCommand() string {
	prefix := ""
	if len(p.Variables) > 0 {
		prefix = strings.Join(p.Variables, " ") + " "
	}
	command := prefix + p.composeCommand() + " up -d --build --remove-orphans"
	if len(p.Start) > 0 {
		command += " " + strings.Join(p.Start, " ")
	}
	if len(p.Stop) > 0 {
		command += " && " + p.composeCommand() + " stop " + strings.Join(p.Stop, " ")
	}
	return command
}

// Local indicates whether the plan runs the project on this computer.
func (p *Plan) Local() bool {
	return remote.IsLocal(p.Server)
}

// onServer wraps a shell command so that it runs on the server: through ssh,
// or in a local shell when the server is this computer. Either way the
// command is a double-quoted argument that a POSIX shell runs, so it's
// quoted the same way.
func (p *Plan) onServer(command string) string {
	if p.Local() {
		return fmt.Sprintf(`sh -c "%s"`, command)
	}
	return fmt.Sprintf(`ssh %s "%s"`, p.Server, command)
}

// remoteCommand wraps a shell command so that it runs in the project directory
// on the server.
func (p *Plan) remoteCommand(command string) string {
	return p.onServer(fmt.Sprintf("cd %s && %s", p.RemoteDirectory, command))
}

// SessionHooks are the commands the project runner executes around creating
// and terminating the project's sessions.
type SessionHooks struct {
	// BeforeCreate runs before sync and forwarding start.
	BeforeCreate []string
	// AfterCreate runs once the project is synced.
	AfterCreate []string
	// BeforeTerminate runs before sync and forwarding stop.
	BeforeTerminate []string
	// AfterTerminate runs after sync and forwarding stop.
	AfterTerminate []string
}

// SessionHooks returns the lifecycle commands for the session file, in the
// order the project runs them:
//
//   - local before_start hooks, then creating the server folder (before the
//     first sync, so generated code is synced);
//   - server before_start hooks, starting the services, and after_start
//     hooks (after the first sync);
//   - before_stop hooks, then stopping the services;
//   - after_stop hooks, once sync and forwarding have stopped.
//
// Stop hooks that fail are reported, and stopping continues.
func (p *Plan) SessionHooks() SessionHooks {
	var hooks SessionHooks
	for _, hook := range p.Hooks {
		if hook.Phase == stack.BeforeStart && hook.Local {
			hooks.BeforeCreate = append(hooks.BeforeCreate, p.hookCommand(hook, false))
		}
	}
	prepare := "mkdir -p " + p.RemoteDirectory
	if stack.Dir == stack.CurrentDir {
		// The server's folder from before the rename keeps its package
		// caches and tools: they move into the new one, so the first start
		// after the rename doesn't download everything again.
		// The command is in double quotes for ssh, so it uses no variables.
		moves := ""
		for _, folder := range []string{"home", "bin"} {
			from, to := stack.LegacyDir+"/"+folder, stack.Dir+"/"+folder
			moves += "if [ -d " + from + " ] && [ ! -e " + to + " ]; then mv " + from + " " + to + "; fi; "
		}
		prepare += " && cd " + p.RemoteDirectory + " && if [ -d " + stack.LegacyDir + " ]; then mkdir -p " + stack.Dir + "; " +
			moves + "rm -rf -- " + stack.LegacyDir + "; fi"
	}
	if len(p.Generated) > 0 {
		prepare += " && cd " + p.RemoteDirectory + " && rm -rf -- " + strings.Join(p.Generated, " ")
	}
	hooks.BeforeCreate = append(hooks.BeforeCreate, p.onServer(prepare))

	for _, hook := range p.Hooks {
		if hook.Phase == stack.BeforeStart && !hook.Local {
			hooks.AfterCreate = append(hooks.AfterCreate, p.hookCommand(hook, false))
		}
	}
	if p.Setup != "" {
		hooks.AfterCreate = append(hooks.AfterCreate, p.remoteCommand("sh "+p.Setup))
	}
	up := p.upCommand()
	if p.StopScript != "" {
		// Containers that ended without "eh down" left volumes behind.
		// Deleting them runs on its own, so that starting doesn't wait.
		up += " && { nohup sh " + p.StopScript + " " + stack.StopScriptTrack + " </dev/null >/dev/null 2>&1 & }"
	}
	hooks.AfterCreate = append(hooks.AfterCreate, p.remoteCommand(up))
	for _, hook := range p.Hooks {
		switch hook.Phase {
		case stack.AfterStart:
			hooks.AfterCreate = append(hooks.AfterCreate, p.hookCommand(hook, false))
		case stack.BeforeStop:
			hooks.BeforeTerminate = append(hooks.BeforeTerminate, p.hookCommand(hook, true))
		case stack.AfterStop:
			hooks.AfterTerminate = append(hooks.AfterTerminate, p.hookCommand(hook, true))
		}
	}
	// Shares end before the services they share, and their tunnel tokens
	// go with them. The project name is validated, so the command is too.
	if cleanup, err := share.CleanupCommand(p.ProjectName); err == nil {
		hooks.BeforeTerminate = append(hooks.BeforeTerminate, p.onServer(cleanup))
	}
	// Stopping must work even if starting failed before the project reached
	// the server, so a missing file means there's nothing to stop.
	needed, stop := p.ComposeFile, p.composeCommand()+" down"
	if p.StopScript != "" {
		needed, stop = p.StopScript, "sh "+p.StopScript
	}
	hooks.BeforeTerminate = append(hooks.BeforeTerminate, p.onServer(fmt.Sprintf("if [ -f %s/%s ]; then cd %s && %s; fi",
		p.RemoteDirectory, needed, p.RemoteDirectory, stop)))
	if p.Secrets != "" {
		// Secrets stay on the server only while the project runs.
		hooks.AfterTerminate = append(hooks.AfterTerminate, p.onServer("rm -rf ~/"+p.Secrets))
	}
	return hooks
}

// hookCommand returns the command that runs a hook. Server hooks run their
// generated script in the project folder on the server; local hooks run in
// the project folder on this computer. Tolerant hooks report failure instead
// of stopping the runner.
func (p *Plan) hookCommand(hook stack.HookStep, tolerant bool) string {
	var command string
	if hook.Local {
		command = localCommand(p.ProjectRoot, hook.Command, runtime.GOOS == "windows")
	} else {
		command = p.remoteCommand("sh " + hook.Script)
	}
	if tolerant {
		command += fmt.Sprintf(` || echo "offload: a %s hook failed; continuing"`, hook.Phase)
	}
	return command
}

// localCommand returns a command that runs a local hook from the project
// root. On POSIX systems the hook runs in its own shell, so that its own
// operators (such as ";") stay contained; on Windows it runs through
// cmd.exe, which the project runner uses.
func localCommand(projectRoot, command string, windows bool) string {
	if windows {
		root := strings.ReplaceAll(projectRoot, "/", `\`)
		return fmt.Sprintf("cd /d %s && %s", root, command)
	}
	return fmt.Sprintf("cd %s && sh -c %s", projectRoot, shellQuote(command))
}

// shellQuote quotes a value as a single POSIX shell word.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// Render produces the content of the offload.yml project file.
func (p *Plan) Render() []byte {
	var out strings.Builder
	line := func(format string, arguments ...any) {
		fmt.Fprintf(&out, format+"\n", arguments...)
	}
	list := func(key string, items []string) {
		line("%s:", key)
		for _, item := range items {
			line("  - %s", yamlQuote(item))
		}
	}

	line("# Generated by Elsehost from elsehost.yaml, and rewritten on every \"eh up\".")
	line("# Don't edit it: change elsehost.yaml instead.")
	line("#")
	if p.Local() {
		line("# Runs this project with Docker on this computer, from a synced copy in")
		line("# %s, so you can open its ports at http://localhost:<port>.", p.RemoteDirectory)
	} else {
		line("# Runs this project on the %q server and forwards its ports to this", p.Server)
		line("# computer, so you can open them at http://localhost:<port>.")
	}
	line("")

	hooks := p.SessionHooks()
	list("beforeCreate", hooks.BeforeCreate)
	list("afterCreate", hooks.AfterCreate)
	list("beforeTerminate", hooks.BeforeTerminate)
	if len(hooks.AfterTerminate) > 0 {
		list("afterTerminate", hooks.AfterTerminate)
	}
	line("")

	line("sync:")
	line("  defaults:")
	line("    ignore:")
	line("      vcs: true")
	line("  %s:", syncSessionName)
	line("    alpha: %s", yamlQuote(p.ProjectRoot))
	line("    beta: %s", yamlQuote(p.SyncDestination()))
	line("    # Changes flow both ways; if both sides change a file, this computer wins.")
	line("    mode: %s", yamlQuote("two-way-resolved"))
	line("    # Wait for the first sync, so that the server has the project files")
	line("    # (including .offload) before the hooks and services start.")
	line("    flushOnCreate: true")
	line("    ignore:")
	line("      paths:")
	for _, ignore := range p.Ignores {
		line("        - %s", yamlQuote(ignore))
	}

	// On this computer, Docker publishes the ports on localhost itself.
	if len(p.Forwards) > 0 && !p.Local() {
		line("")
		line("forward:")
		for _, forward := range p.Forwards {
			line("  # Service %q: http://localhost:%d", forward.Service, forward.LocalPort)
			line("  %s:", forward.Name)
			line("    source: %s", yamlQuote(forward.Source()))
			line("    destination: %s", yamlQuote(forward.Destination(p.Server)))
		}
	}

	return []byte(out.String())
}

// SyncDestination returns the sync session's server side: an SSH URL, or a
// local path when the server is this computer.
func (p *Plan) SyncDestination() string {
	if p.Local() {
		return p.RemoteDirectory
	}
	return p.Server + ":" + p.RemoteDirectory
}

// yamlQuote quotes a string for YAML. Single-quoted scalars only need single
// quotes doubled, which keeps embedded double quotes (as in shell commands)
// readable.
func yamlQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
