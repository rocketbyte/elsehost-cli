// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package manifest

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	// projectNamePattern matches valid project names (Compose project names
	// that are also safe folder names on the server).
	projectNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	// serviceNamePattern matches valid service names.
	serviceNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	// envNamePattern matches portable environment variable names.
	envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// EnvironmentPattern matches environment names, which are passed to
	// commands, such as Nx configuration names.
	// environmentArgsPattern matches arguments that are safe to add to a
	// shell command: words of letters, digits, and = : . _ , / @ + % -.
	environmentArgsPattern = regexp.MustCompile(`^[A-Za-z0-9=:._,/@+%-]+(?: [A-Za-z0-9=:._,/@+%-]+)*$`)
	EnvironmentPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
	// imagePattern matches image references without whitespace or shell
	// syntax. Docker validates the reference itself.
	imagePattern = regexp.MustCompile(`^[a-z0-9][A-Za-z0-9._/:@-]*$`)
	// volumeNamePattern matches named volumes.
	volumeNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	// safePathPattern matches project paths that are safe to embed in the
	// commands and files Offload generates.
	safePathPattern = regexp.MustCompile(`^[A-Za-z0-9._@+][A-Za-z0-9._@+/ -]*$`)
	// memoryPattern matches memory sizes, as Compose reads them.
	memoryPattern = regexp.MustCompile(`(?i)^[0-9]+(?:\.[0-9]+)?(?:[bkmg]|[kmg]b)?$`)
)

// Port is a parsed port declaration.
type Port struct {
	// Local is the port on this computer (and the server's loopback
	// interface).
	Local uint16
	// Container is the port the service listens on in its container.
	Container uint16
}

// ParsePort parses "<container>" or "<local>:<container>".
func ParsePort(value string) (Port, error) {
	local, container, mapped := strings.Cut(strings.TrimSpace(value), ":")
	if !mapped {
		container = local
	}
	parse := func(text string) (uint16, error) {
		number, err := strconv.Atoi(text)
		if err != nil || number < 1 || number > 65535 {
			return 0, fmt.Errorf("%q isn't a port: use a number from 1 to 65535, as \"3000\" or \"8080:3000\" (local:container)", value)
		}
		return uint16(number), nil
	}
	containerPort, err := parse(container)
	if err != nil {
		return Port{}, err
	}
	localPort := containerPort
	if mapped {
		if localPort, err = parse(local); err != nil {
			return Port{}, err
		}
	}
	return Port{Local: localPort, Container: containerPort}, nil
}

// String formats the port as it's written in a manifest.
func (p Port) String() string {
	if p.Local == p.Container {
		return strconv.Itoa(int(p.Container))
	}
	return fmt.Sprintf("%d:%d", p.Local, p.Container)
}

// ParsedPorts returns the ports the service opens: its own, then its
// processes' ports. It assumes a valid manifest and skips invalid entries.
func (s *Service) ParsedPorts() []Port {
	var ports []Port
	for _, value := range s.Ports {
		if port, err := ParsePort(value); err == nil {
			ports = append(ports, port)
		}
	}
	for _, process := range s.Processes {
		ports = append(ports, process.ParsedPorts()...)
	}
	return ports
}

// ParsedPorts returns the process's parsed ports. It assumes a valid
// manifest and skips invalid entries.
func (p *Process) ParsedPorts() []Port {
	var ports []Port
	for _, value := range p.Ports {
		if port, err := ParsePort(value); err == nil {
			ports = append(ports, port)
		}
	}
	return ports
}

// Volume is a parsed volume declaration.
type Volume struct {
	// Name is the named volume, or empty for a bind mount.
	Name string
	// Source is the bind mount's project path, cleaned and relative to the
	// project root (such as "config" or "."), or empty for a named volume.
	Source string
	// Target is the container path.
	Target string
	// ReadOnly indicates a read-only mount.
	ReadOnly bool
}

// ParseVolume parses "<name>:<target>[:ro|rw]" or "./<path>:<target>[:ro|rw]".
func ParseVolume(value string) (Volume, error) {
	parts := strings.Split(value, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return Volume{}, fmt.Errorf("%q isn't a volume: use \"<name>:/path\" or \"./folder:/path\", optionally followed by \":ro\"", value)
	}
	volume := Volume{Target: parts[1]}
	if len(parts) == 3 {
		switch parts[2] {
		case "ro":
			volume.ReadOnly = true
		case "rw":
		default:
			return Volume{}, fmt.Errorf("%q: the mode must be \"ro\" or \"rw\"", value)
		}
	}
	if !path.IsAbs(volume.Target) || strings.ContainsAny(volume.Target, "\x00\n") {
		return Volume{}, fmt.Errorf("%q: the container path must be absolute, as \"/data\"", value)
	}
	source := parts[0]
	if source == "." || strings.HasPrefix(source, "./") || strings.HasPrefix(source, "../") || strings.HasPrefix(source, "/") || strings.HasPrefix(source, "~") {
		cleaned, err := projectPath(source)
		if err != nil {
			return Volume{}, fmt.Errorf("%q: %v", value, err)
		}
		volume.Source = cleaned
		return volume, nil
	}
	if !volumeNamePattern.MatchString(source) {
		return Volume{}, fmt.Errorf("%q: a volume name uses letters, digits, dots, dashes, and underscores; mount a project folder as \"./folder:/path\"", value)
	}
	volume.Name = source
	return volume, nil
}

// ParsedVolumes returns the service's parsed volumes. It assumes a valid
// manifest and skips invalid entries.
func (s *Service) ParsedVolumes() []Volume {
	var volumes []Volume
	for _, value := range s.Volumes {
		if volume, err := ParseVolume(value); err == nil {
			volumes = append(volumes, volume)
		}
	}
	return volumes
}

// projectPath validates a path that must stay inside the project and returns
// it cleaned, in POSIX form, relative to the project root ("." for the root).
func projectPath(value string) (string, error) {
	if value == "" {
		return "", fmt.Errorf("the path is empty")
	}
	slashed := strings.ReplaceAll(value, "\\", "/")
	if path.IsAbs(slashed) || strings.HasPrefix(slashed, "~") || len(slashed) > 1 && slashed[1] == ':' {
		return "", fmt.Errorf("%q must be relative to the project folder", value)
	}
	cleaned := path.Clean(slashed)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("%q is outside the project folder", value)
	}
	if cleaned != "." && !safePathPattern.MatchString(cleaned) {
		return "", fmt.Errorf("%q has unsupported characters: use letters, digits, spaces, and . _ - @ + /", value)
	}
	return cleaned, nil
}

// ProjectPath returns a valid project path in its clean form. It assumes a
// valid manifest.
func ProjectPath(value string) string {
	cleaned, err := projectPath(value)
	if err != nil {
		return value
	}
	return cleaned
}

// validator collects problems.
type validator struct {
	problems []Problem
}

// add records a problem.
func (v *validator) add(message string, segments ...any) {
	v.problems = append(v.problems, newProblem(message, segments...))
}

// command checks a shell command.
func (v *validator) command(value, what string, segments ...any) {
	if strings.TrimSpace(value) == "" {
		v.add(what+" is empty", segments...)
	} else if strings.ContainsRune(value, 0) {
		v.add(what+" contains a NUL character", segments...)
	}
}

// path checks a project path.
func (v *validator) path(value string, segments ...any) {
	if _, err := projectPath(value); err != nil {
		v.add(err.Error(), segments...)
	}
}

// env checks variables: their names, and values without NUL characters.
func (v *validator) env(env map[string]string, segments ...any) {
	for _, key := range sortedKeys(env) {
		at := append(append([]any{}, segments...), key)
		if !envNamePattern.MatchString(key) {
			v.add(fmt.Sprintf("%q isn't a valid variable name: use letters, digits, and underscores", key), at...)
		} else if strings.ContainsRune(env[key], 0) {
			v.add("the value contains a NUL character", at...)
		}
	}
}

// healthcheck checks a health check.
func (v *validator) healthcheck(check *Healthcheck, segments ...any) {
	at := func(more ...any) []any { return append(append([]any{}, segments...), more...) }
	v.command(check.Test, "the health check command", at()...)
	v.duration(check.Interval, at("interval")...)
	v.duration(check.Timeout, at("timeout")...)
	v.duration(check.StartPeriod, at("start_period")...)
	if check.Retries < 0 {
		v.add("retries can't be negative", at("retries")...)
	}
}

// duration checks a duration such as "5s".
func (v *validator) duration(value string, segments ...any) {
	if value == "" {
		return
	}
	if d, err := time.ParseDuration(value); err != nil || d <= 0 {
		v.add(fmt.Sprintf("%q isn't a duration: use a value such as \"5s\" or \"1m30s\"", value), segments...)
	}
}

// validate returns every problem in the manifest.
func (m *Manifest) validate() []Problem {
	v := &validator{}
	if m.Version != Version {
		if m.Version == 0 {
			v.add(fmt.Sprintf("set \"version: %d\"", Version), "version")
		} else {
			v.add(fmt.Sprintf("version %d isn't supported: this version of Elsehost reads version %d (update Elsehost to read newer files)", m.Version, Version), "version")
		}
	}
	if m.Name != "" && !projectNamePattern.MatchString(m.Name) {
		v.add("use up to 63 lowercase letters, digits, dashes, and underscores, starting with a letter or digit", "name")
	}

	switch {
	case m.Compose != "" && len(m.Services) > 0:
		v.add("declare either services or a Compose file, not both", "compose")
	case m.Compose != "":
		v.path(m.Compose, "compose")
	case len(m.Services) == 0:
		v.add("there's nothing to run: declare services, or \"compose: <file>\" to use a Compose file", "services")
	}

	seen := make(map[string]bool, len(m.Environments))
	for i, environment := range m.Environments {
		name := environment.Name
		switch {
		case !EnvironmentPattern.MatchString(name):
			v.add("an environment name uses up to 63 letters, digits, dots, dashes, and underscores, starting with a letter or digit", "environments", i)
		case seen[name]:
			v.add("this environment is listed twice", "environments", i)
		}
		seen[name] = true
		v.env(environment.Env, "environments", name, "env")
	}

	m.validateHooks(v)
	for i, ignore := range m.Sync.Ignore {
		if strings.TrimSpace(ignore) == "" || strings.ContainsAny(ignore, "\x00\n\r") {
			v.add("an ignore pattern must be a single, non-empty line", "sync", "ignore", i)
		}
	}

	m.validateServices(v)
	return v.problems
}

// validateHooks checks lifecycle hooks.
func (m *Manifest) validateHooks(v *validator) {
	phases := []struct {
		key   string
		hooks []Hook
	}{
		{"before_start", m.Hooks.BeforeStart},
		{"after_start", m.Hooks.AfterStart},
		{"before_stop", m.Hooks.BeforeStop},
		{"after_stop", m.Hooks.AfterStop},
	}
	for _, phase := range phases {
		for i, hook := range phase.hooks {
			v.command(hook.Run, "the hook command", "hooks", phase.key, i)
		}
	}
}

// validateServices checks services and the relationships between them.
func (m *Manifest) validateServices(v *validator) {
	names := make(map[string]bool, len(m.Services))
	localPorts := make(map[uint16]string)
	for _, service := range m.Services {
		at := func(segments ...any) []any {
			return append([]any{"services", service.Name}, segments...)
		}
		if names[service.Name] {
			v.add("this service is declared twice", at()...)
		}
		names[service.Name] = true
		if !serviceNamePattern.MatchString(service.Name) {
			v.add("a service name uses up to 63 lowercase letters, digits, dashes, and underscores, starting with a letter or digit", at()...)
		}
		service.validate(v, at)

		if !service.IsEnabled() {
			continue
		}
		// Ports of a service and of its processes open on this computer
		// side by side, and its processes share the container's network.
		containerPorts := make(map[uint16]bool)
		declare := func(owner string, ports []string, segments ...any) {
			for i, value := range ports {
				port, err := ParsePort(value)
				if err != nil {
					continue
				}
				field := append(append([]any{}, segments...), "ports", i)
				if other, used := localPorts[port.Local]; used {
					v.add(fmt.Sprintf("local port %d is also used by %s; map one of them to another local port, as \"%d:%d\"",
						port.Local, other, port.Local+1, port.Container), field...)
					continue
				}
				if containerPorts[port.Container] {
					v.add(fmt.Sprintf("container port %d is listed twice in this service; apps in one service share its network, so each listens on its own port", port.Container), field...)
					continue
				}
				localPorts[port.Local] = owner
				containerPorts[port.Container] = true
			}
		}
		declare(fmt.Sprintf("service %q", service.Name), service.Ports, at()...)
		for _, process := range service.Processes {
			declare(fmt.Sprintf("process %q", process.Name), process.Ports, at("processes", process.Name)...)
		}
	}

	// Arguments by environment name the manifest's environments, and are
	// plain words, since they're added to a shell command.
	checkArgs := func(args EnvironmentArgs, segments ...any) {
		seen := map[string]bool{}
		for _, arg := range args {
			at := append(append([]any{}, segments...), "environments", arg.Name)
			switch {
			case seen[arg.Name]:
				v.add(fmt.Sprintf("environment %q is listed twice", arg.Name), at...)
			case !m.Environments.Has(arg.Name):
				v.add(fmt.Sprintf("%q isn't one of the environments; add it to the top-level \"environments\" list", arg.Name), at...)
			case arg.Args != "" && !environmentArgsPattern.MatchString(arg.Args):
				v.add("use plain arguments, such as --configuration=test, without quotes or shell characters", at...)
			}
			seen[arg.Name] = true
		}
	}
	for _, service := range m.Services {
		if len(service.Environments) > 0 {
			if service.Mode() != ModeScript || len(service.Processes) > 0 {
				v.add("environments apply to a script; for processes, set them on each process", "services", service.Name, "environments")
			} else {
				checkArgs(service.Environments, "services", service.Name)
			}
		}
		for _, process := range service.Processes {
			checkArgs(process.Environments, "services", service.Name, "processes", process.Name)
		}
	}

	// Services and processes are started and stopped by name, so their
	// names must be unique across both.
	owners := make(map[string]string)
	for _, service := range m.Services {
		owners[service.Name] = ""
	}
	for _, service := range m.Services {
		for _, process := range service.Processes {
			if owner, taken := owners[process.Name]; taken {
				what := fmt.Sprintf("a service is named %q", process.Name)
				if owner != "" {
					what = fmt.Sprintf("service %q has a process with that name", owner)
				}
				v.add(what+"; rename one, so that each can be started and stopped by name", "services", service.Name, "processes", process.Name)
				continue
			}
			owners[process.Name] = service.Name
		}
	}

	// Uses name services or processes, other than the app itself.
	checkUses := func(uses Uses, self string, segments ...any) {
		for _, target := range sortedKeys(uses) {
			at := append(append([]any{}, segments...), "uses", target)
			if _, ok := owners[target]; !ok {
				v.add(fmt.Sprintf("there's no service or process named %q", target), at...)
			} else if target == self {
				v.add("an app can't use itself", at...)
			}
			v.env(uses[target], at...)
		}
	}
	for _, service := range m.Services {
		checkUses(service.Uses, service.Name, "services", service.Name)
		for _, process := range service.Processes {
			checkUses(process.Uses, process.Name, "services", service.Name, "processes", process.Name)
		}
	}

	// Dependencies must exist, be enabled when the dependent is, and not
	// form cycles.
	for _, service := range m.Services {
		for i, dependency := range service.DependsOn {
			target := m.Services.Get(dependency)
			switch {
			case dependency == service.Name:
				v.add("a service can't depend on itself", "services", service.Name, "depends_on", i)
			case target == nil:
				v.add(fmt.Sprintf("there's no service named %q", dependency), "services", service.Name, "depends_on", i)
			case service.IsEnabled() && !target.IsEnabled():
				v.add(fmt.Sprintf("%q is disabled; enable it, or disable this service too", dependency), "services", service.Name, "depends_on", i)
			}
		}
	}
	if cycle := m.dependencyCycle(); cycle != nil {
		v.add("services depend on each other in a cycle: "+strings.Join(cycle, " → "), "services", cycle[0], "depends_on")
	}
}

// validate checks one service.
func (s *Service) validate(v *validator, at func(...any) []any) {
	mode := s.Mode()
	if s.Image == "" && s.Build == nil {
		if mode == ModeScript {
			v.add("a script needs an image or build to run in, such as \"image: node:22-bookworm\"", at("image")...)
		} else {
			v.add("set \"script\" (with an image to run it in), \"image\", or \"build\"", at()...)
		}
	}
	if s.Image != "" && !imagePattern.MatchString(s.Image) {
		v.add(fmt.Sprintf("%q isn't an image reference", s.Image), at("image")...)
	}
	if s.Build != nil {
		v.path(s.Build.Context, at("build", "context")...)
		if s.Build.Dockerfile != "" {
			if context, err := projectPath(s.Build.Context); err == nil {
				v.path(path.Join(context, s.Build.Dockerfile), at("build", "dockerfile")...)
			}
		}
		for key := range s.Build.Args {
			if !envNamePattern.MatchString(key) {
				v.add(fmt.Sprintf("%q isn't a valid build argument name", key), at("build", "args", key)...)
			}
		}
	}

	if mode == ModeScript {
		if len(s.Processes) > 0 {
			if s.Script != "" {
				v.add("use \"script\" or \"processes\", not both: processes run side by side instead of one script", at("processes")...)
			}
			seen := make(map[string]bool, len(s.Processes))
			for _, process := range s.Processes {
				switch {
				case !serviceNamePattern.MatchString(process.Name):
					v.add(fmt.Sprintf("%q isn't a valid process name: use lowercase letters, digits, dashes, and underscores", process.Name), at("processes", process.Name)...)
				case seen[process.Name]:
					v.add(fmt.Sprintf("there are two processes named %q", process.Name), at("processes", process.Name)...)
				}
				seen[process.Name] = true
				s.validateProcess(v, process, func(segments ...any) []any { return at(append([]any{"processes", process.Name}, segments...)...) })
			}
		} else {
			v.command(s.Script, "the script", at("script")...)
		}
		if s.Command != "" {
			v.add("use \"script\" or \"command\", not both: \"command\" overrides an image's own command", at("command")...)
		}
		if s.WorkingDir != "" {
			v.path(s.WorkingDir, at("working_dir")...)
		}
		if s.Install != "" {
			v.command(s.Install, "the install command", at("install")...)
		}
		for i, file := range s.InstallWatch {
			v.path(path.Join(ProjectPath(defaultString(s.WorkingDir, ".")), file), at("install_watch", i)...)
		}
		if len(s.InstallWatch) > 0 && s.Install == "" {
			v.add("install_watch needs an install command", at("install_watch")...)
		}
		for i, command := range s.Before {
			v.command(command, "the command", at("before", i)...)
		}
		switch s.User {
		case "", UserOwner, UserRoot:
		default:
			v.add(fmt.Sprintf("use %q (the project folder's owner, the default) or %q", UserOwner, UserRoot), at("user")...)
		}
	} else {
		scriptOnly := []struct {
			key string
			set bool
		}{
			{"working_dir", s.WorkingDir != ""},
			{"install", s.Install != ""},
			{"install_watch", len(s.InstallWatch) > 0},
			{"before", len(s.Before) > 0},
			{"user", s.User != ""},
			{"uses", len(s.Uses) > 0},
		}
		for _, field := range scriptOnly {
			if field.set {
				v.add(fmt.Sprintf("%s only applies to script services: add a \"script\" to run, or remove it", field.key), at(field.key)...)
			}
		}
		if s.Command != "" {
			v.command(s.Command, "the command", at("command")...)
		}
	}

	for i, value := range s.Ports {
		if _, err := ParsePort(value); err != nil {
			v.add(err.Error(), at("ports", i)...)
		}
	}
	v.env(s.Env, at("env")...)
	for i, file := range s.EnvFile {
		v.path(file, at("env_file", i)...)
	}
	for i, value := range s.Volumes {
		if _, err := ParseVolume(value); err != nil {
			v.add(err.Error(), at("volumes", i)...)
		}
	}
	if s.Healthcheck != nil {
		v.healthcheck(s.Healthcheck, at("healthcheck")...)
	}
	if r := s.Resources; r != nil {
		if r.CPUs < 0 {
			v.add("cpus must be a positive number, such as 2 or 0.5", at("resources", "cpus")...)
		}
		if r.Memory != "" && !memoryPattern.MatchString(r.Memory) {
			v.add(fmt.Sprintf("%q isn't a memory size: use a value such as \"4g\" or \"512m\"", r.Memory), at("resources", "memory")...)
		}
	}
}

// validateProcess checks one of a script service's processes.
func (s *Service) validateProcess(v *validator, process Process, at func(...any) []any) {
	v.command(process.Command, "the command", at()...)
	if process.WorkingDir != "" {
		v.path(process.WorkingDir, at("working_dir")...)
	}
	v.env(process.Env, at("env")...)
	for i, value := range process.Ports {
		if _, err := ParsePort(value); err != nil {
			v.add(err.Error(), at("ports", i)...)
		}
	}
	if process.Healthcheck != nil {
		v.healthcheck(process.Healthcheck, at("healthcheck")...)
	}
}

// dependencyCycle returns the services in a dependency cycle, starting and
// ending with the same service, or nil if there's none.
func (m *Manifest) dependencyCycle() []string {
	const (
		unvisited = iota
		visiting
		done
	)
	state := make(map[string]int, len(m.Services))
	var stack []string
	var visit func(name string) []string
	visit = func(name string) []string {
		service := m.Services.Get(name)
		if service == nil {
			return nil
		}
		switch state[name] {
		case visiting:
			for i, entry := range stack {
				if entry == name {
					return append(append([]string(nil), stack[i:]...), name)
				}
			}
		case done:
			return nil
		}
		state[name] = visiting
		stack = append(stack, name)
		for _, dependency := range service.DependsOn {
			if dependency != name {
				if cycle := visit(dependency); cycle != nil {
					return cycle
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[name] = done
		return nil
	}
	for _, service := range m.Services {
		if cycle := visit(service.Name); cycle != nil {
			return cycle
		}
	}
	return nil
}

// defaultString returns value, or fallback if value is empty.
func defaultString(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
