// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package stack turns a project manifest into the files that run it on a
// server: a Compose file (for manifests that list services), the entrypoint
// that wraps scripts in containers, and the scripts for server-side hooks.
//
// Output depends only on the manifest and the options, so the same manifest
// always runs the same way, on any computer.
package stack

import (
	"fmt"
	"path"
	"regexp"
	"sort"

	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/manifest"
)

// The project's own folder for generated files and this computer's state.
const (
	// CurrentDir is the folder's name.
	CurrentDir = ".elsehost"
	// LegacyDir is its name before the rename. A project that was running
	// when the runtime was upgraded keeps using it until it stops; then it's
	// renamed to CurrentDir (see UseDir).
	LegacyDir = ".offload"
)

// Locations of generated files and state, relative to the project root. They
// are in Dir, which UseDir sets.
var (
	// Dir holds generated files and the containers' home folder.
	Dir string
	// ComposeFile is the generated Compose file.
	ComposeFile string
	// Entrypoint is the generated entrypoint for script services.
	Entrypoint string
	// HooksDir holds generated server hook scripts.
	HooksDir string
	// Home is the home folder of script services: package manager caches
	// and user-installed tools persist there on the server. It isn't synced.
	Home string
	// SessionFile is the generated session-format project file that the
	// project runner executes.
	SessionFile string
	// Gitignore keeps generated files out of version control.
	Gitignore string
	// DiscoveredPortsFile remembers ports that services were found listening
	// on, beyond the ones the project file declares, so that they open from
	// the start next time. It's specific to this computer, so it isn't synced.
	DiscoveredPortsFile string
	// LocalPortsFile maps ports that the project file declares to the ports
	// they open at on this computer instead, because they're taken here. It's
	// specific to this computer, so it isn't synced.
	LocalPortsFile string
	// ActivityFile is the project's activity log: what up, down, start,
	// stop, and remove printed, from any client (see package activity). It's
	// specific to this computer, so it isn't synced.
	ActivityFile string
	// ProposalFile is a project file proposed by "eh configure", and
	// ProposalInfoFile its summary, questions, and validation. The
	// developer applies or discards them.
	ProposalFile     string
	ProposalInfoFile string
	// EnvironmentsScript sets the chosen environment's variables. The
	// entrypoint sources it before installing and running anything.
	EnvironmentsScript string
	// ProcessesDir holds the generated process-compose configurations, one
	// per service with processes.
	ProcessesDir string
	// ToolsScript installs the tools that services need on the server. It
	// runs on the server before the services start.
	ToolsScript string
	// ToolsDir is where tools are installed on the server. It isn't synced.
	ToolsDir string
	// StopScript stops the project on the server, and deletes what no later
	// start uses.
	StopScript string
	// SelectionFile is where this computer's choice of what runs is kept.
	// It isn't committed: each developer chooses for themselves.
	SelectionFile string

	// GeneratedPaths are the files and folders in Dir that Build generates.
	// They're recreated on every start, so files that aren't generated
	// anymore are removed from them (see Outputs).
	GeneratedPaths []string
)

func init() {
	UseDir(CurrentDir)
}

// UseDir points the locations above at a folder: CurrentDir, or LegacyDir
// for a project that's still running from before the rename. A command
// works on one project, so it's set once, when the project is opened.
func UseDir(dir string) {
	Dir = dir
	ComposeFile = Dir + "/compose.yaml"
	Entrypoint = Dir + "/entrypoint.sh"
	HooksDir = Dir + "/hooks"
	Home = Dir + "/home"
	SessionFile = Dir + "/session.yml"
	Gitignore = Dir + "/.gitignore"
	DiscoveredPortsFile = Dir + "/ports.json"
	LocalPortsFile = Dir + "/local-ports.json"
	ActivityFile = Dir + "/activity.log"
	ProposalFile = Dir + "/proposal.yml"
	ProposalInfoFile = Dir + "/proposal.json"
	EnvironmentsScript = Dir + "/environments.sh"
	ProcessesDir = Dir + "/processes"
	ToolsScript = Dir + "/tools.sh"
	ToolsDir = Dir + "/bin"
	StopScript = Dir + "/stop.sh"
	SelectionFile = Dir + "/selection.json"
	GeneratedPaths = []string{ComposeFile, Entrypoint, HooksDir, ProcessesDir, ToolsScript, StopScript, EnvironmentsScript}
}

// Fixed locations, relative to the project root.
const (
	// EjectedComposeFile is where "offload eject" writes the Compose file.
	EjectedComposeFile = "compose.yaml"
	// EjectedEntrypoint is where "offload eject" writes the entrypoint.
	EjectedEntrypoint = "docker/dev-entrypoint.sh"

	// GitignoreContent is the content of Gitignore.
	GitignoreContent = "# Generated by Elsehost and recreated on every \"eh up\".\n*\n"
	// workspace is where the project folder is mounted in script services.
	workspace = "/workspace"
)

// Phase is a lifecycle hook phase.
type Phase string

// Hook phases, in the order they run.
const (
	BeforeStart Phase = "before_start"
	AfterStart  Phase = "after_start"
	BeforeStop  Phase = "before_stop"
	AfterStop   Phase = "after_stop"
)

// HookStep is one hook command, ready to run.
type HookStep struct {
	// Phase is when the step runs.
	Phase Phase
	// Local indicates a step that runs on this computer.
	Local bool
	// Command is the hook's shell command, as written in the manifest.
	Command string
	// Script is the generated script that runs a server step, relative to
	// the project root. It's empty for local steps.
	Script string
}

// Options control generation.
type Options struct {
	// ProjectName is the Compose project name.
	ProjectName string
	// Eject generates a Compose file and entrypoint for the project root,
	// owned by the developer, instead of the generated ones in Dir.
	Eject bool
	// RegistryLogins makes installs read the project's registry logins,
	// which "offload up" puts on the server (see FindRegistryLogins).
	RegistryLogins bool
	// StartInterval checks services often only until they're ready, which
	// needs Docker Engine 25 (see doctor.Report). Without it, they're
	// checked as often for as long as they run.
	StartInterval bool
}

// Files are the generated files and the facts callers need to run them.
type Files struct {
	// ComposeFile is the Compose file to run, relative to the project root:
	// the generated one, or the manifest's own.
	ComposeFile string
	// Compose is the generated Compose file content, or nil when the
	// manifest names its own Compose file.
	Compose []byte
	// Entrypoint is the entrypoint content, or nil when no service runs a
	// script.
	Entrypoint []byte
	// Scripts are generated hook scripts, keyed by path relative to the
	// project root.
	Scripts map[string][]byte
	// Processes are the generated process-compose configurations, keyed by
	// path relative to the project root.
	Processes map[string][]byte
	// Tools is the script that installs tools on the server, or nil when no
	// service needs any.
	Tools []byte
	// Stop is the script that stops the project on the server, or nil when
	// it's ejected.
	Stop []byte
	// Environments is the script that sets the chosen environment's
	// variables, or nil when no environment has any.
	Environments []byte
	// Hooks are the manifest's hooks in run order within each phase.
	Hooks []HookStep
	// Ignores are sync ignore patterns: what the generated files need plus
	// the manifest's own.
	Ignores []string
}

// Output is a generated file.
type Output struct {
	Content []byte
	// Executable indicates a script that runs directly.
	Executable bool
}

// Outputs returns the files that run the project, keyed by path relative
// to the project root, for a project that isn't ejected. Paths are in
// GeneratedPaths, or in one of its folders.
func (f *Files) Outputs() map[string]Output {
	outputs := map[string]Output{}
	add := func(path string, content []byte, executable bool) {
		if content != nil {
			outputs[path] = Output{Content: content, Executable: executable}
		}
	}
	if f.ComposeFile == ComposeFile {
		add(ComposeFile, f.Compose, false)
	}
	add(Entrypoint, f.Entrypoint, true)
	add(ToolsScript, f.Tools, false)
	add(StopScript, f.Stop, false)
	add(EnvironmentsScript, f.Environments, false)
	for path, content := range f.Scripts {
		add(path, content, false)
	}
	for path, content := range f.Processes {
		add(path, content, false)
	}
	return outputs
}

// projectNamePattern matches valid Compose project names.
var projectNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Build generates the files that run a valid manifest.
func Build(m *manifest.Manifest, options Options) (*Files, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if !projectNamePattern.MatchString(options.ProjectName) {
		return nil, fmt.Errorf("invalid project name %q", options.ProjectName)
	}
	files := &Files{Scripts: map[string][]byte{}}

	if m.Compose != "" {
		if options.Eject {
			return nil, fmt.Errorf("this project already uses its own Compose file (%s)", m.Compose)
		}
		files.ComposeFile = manifest.ProjectPath(m.Compose)
	} else {
		projectSource, entrypoint := "..", Entrypoint
		files.ComposeFile = ComposeFile
		if options.Eject {
			projectSource, entrypoint = ".", EjectedEntrypoint
			files.ComposeFile = EjectedComposeFile
		}
		compose, scripts, err := buildCompose(m, options.ProjectName, projectSource, entrypoint, options)
		if err != nil {
			return nil, err
		}
		files.Compose = compose
		if scripts {
			files.Entrypoint = []byte(entrypointScript)
		}
	}

	if !options.Eject {
		files.Stop = stopScript(files.ComposeFile, options.ProjectName)
	}

	files.Hooks, files.Scripts = buildHooks(m.Hooks)

	files.Processes = map[string][]byte{}
	if m.Compose == "" {
		for _, service := range m.Services.Enabled() {
			if len(service.Processes) == 0 {
				continue
			}
			if options.Eject {
				return nil, fmt.Errorf("service %s runs processes, which can't be ejected to a Compose file yet; give each process its own service first", service.Name)
			}
			content, err := processesFile(service)
			if err != nil {
				return nil, err
			}
			files.Processes[processesConfig(service.Name)] = content
		}
		if len(files.Processes) > 0 {
			files.Tools = toolsScript(Supervisor)
		}
		files.Environments = environmentsScript(m.Environments)
		if options.Eject && (files.Environments != nil || usesAnything(m)) {
			return nil, fmt.Errorf("environments with env, and uses, can't be ejected to a Compose file yet; move them into each service's env first")
		}
	}

	// Tools are installed on the server, so they're never synced (nor
	// deleted from the server by sync).
	files.Ignores = []string{"/" + Home, "/" + SessionFile, "/" + SessionFile + ".lock", "/" + DiscoveredPortsFile, "/" + LocalPortsFile, "/" + ActivityFile, "/" + ActivityFile + ".1", "/" + ToolsDir,
		"/" + ProposalFile, "/" + ProposalInfoFile, "/" + SelectionFile}
	if Dir == CurrentDir {
		// The server's folder from before the rename: its home and tools
		// move into Dir before the first sync (see autoconfig), and the
		// rest is removed. Until then, sync leaves it alone.
		files.Ignores = append(files.Ignores, "/"+LegacyDir)
	}
	files.Ignores = append(files.Ignores, m.Sync.Ignore...)
	return files, nil
}

// buildHooks lists the manifest's hooks as steps and generates a script for
// each server step, so commands reach the server without shell quoting.
func buildHooks(hooks manifest.Hooks) ([]HookStep, map[string][]byte) {
	phases := []struct {
		phase Phase
		hooks []manifest.Hook
	}{
		{BeforeStart, hooks.BeforeStart},
		{AfterStart, hooks.AfterStart},
		{BeforeStop, hooks.BeforeStop},
		{AfterStop, hooks.AfterStop},
	}
	var steps []HookStep
	scripts := map[string][]byte{}
	for _, phase := range phases {
		for i, hook := range phase.hooks {
			step := HookStep{Phase: phase.phase, Local: hook.Local, Command: hook.Run}
			if !hook.Local {
				step.Script = path.Join(HooksDir, fmt.Sprintf("%s-%d.sh", phase.phase, i+1))
				scripts[step.Script] = hookScript(phase.phase, i, hook.Run)
			}
			steps = append(steps, step)
		}
	}
	return steps, scripts
}

// ScriptPaths returns the generated script paths in a stable order.
func (f *Files) ScriptPaths() []string {
	paths := make([]string, 0, len(f.Scripts))
	for scriptPath := range f.Scripts {
		paths = append(paths, scriptPath)
	}
	sort.Strings(paths)
	return paths
}
