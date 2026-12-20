// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package stack

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

const (
	// SelectionFile is where this computer's choice of what runs is kept.
	// It isn't committed: each developer chooses for themselves.
	SelectionFile = Dir + "/selection.json"
	// ProcessesSocket is the control socket of a sandbox's process-compose,
	// inside its container.
	ProcessesSocket = "/tmp/offload-processes.sock"
	// EnvironmentVariable gives script services the chosen environment.
	EnvironmentVariable = "OFFLOAD_ENVIRONMENT"
	// selectedVariable gives a sandbox the processes to start.
	selectedVariable = "OFFLOAD_SELECTED"
)

// Selection is a developer's choice of what runs and in which environment.
type Selection struct {
	// Only are the services and processes to run; nil means all, and an
	// empty list nothing.
	Only []string `json:"only"`
	// Environment is one of the manifest's environments; empty means the
	// default (the first).
	Environment string `json:"environment,omitempty"`
}

// Resolved is a selection applied to a manifest.
type Resolved struct {
	// Environment is the environment to run in, or empty if the manifest
	// declares none.
	Environment string
	// Start are the services to start, with the services they depend on, in
	// manifest order.
	Start []string
	// Stop are the enabled services that aren't started.
	Stop []string
	// Processes are the processes to start in each sandbox that's started,
	// unless every one of them is.
	Processes map[string][]string
	// All indicates that everything enabled runs.
	All bool
	// running is what runs, when an app uses another, so that the apps
	// that use it know (see Uses).
	running []string
}

// Names returns the names that a selection can use: the enabled services
// and their processes.
func Names(m *manifest.Manifest) []string {
	var names []string
	for _, service := range m.Services.Enabled() {
		names = append(names, service.Name)
		for _, process := range service.Processes {
			names = append(names, process.Name)
		}
	}
	return names
}

// Resolve applies a selection to a manifest. A selected process starts its
// sandbox, and a started service starts the services it depends on.
func Resolve(m *manifest.Manifest, selection Selection) (*Resolved, error) {
	resolved, err := resolve(m, selection)
	if err != nil {
		return nil, err
	}
	if usesAnything(m) {
		resolved.running = resolved.Running(m)
	}
	return resolved, nil
}

// resolve applies a selection to a manifest (see Resolve).
func resolve(m *manifest.Manifest, selection Selection) (*Resolved, error) {
	resolved := &Resolved{Processes: map[string][]string{}}
	switch {
	case selection.Environment == "" && len(m.Environments) > 0:
		resolved.Environment = m.Environments.Default()
	case selection.Environment != "" && !m.Environments.Has(selection.Environment):
		if len(m.Environments) == 0 {
			return nil, fmt.Errorf("the project file doesn't declare environments, so %q can't be chosen", selection.Environment)
		}
		return nil, fmt.Errorf("there's no environment named %q; choose one of: %s", selection.Environment, strings.Join(m.Environments.Names(), ", "))
	default:
		resolved.Environment = selection.Environment
	}
	enabled := m.Services.Enabled()
	if selection.Only != nil && len(selection.Only) == 0 {
		return nil, fmt.Errorf("nothing is chosen to run; choose what runs with \"eh select\"")
	}
	if len(selection.Only) == 0 {
		resolved.All = true
		for _, service := range enabled {
			resolved.Start = append(resolved.Start, service.Name)
		}
		return resolved, nil
	}
	if m.Compose != "" {
		return nil, fmt.Errorf("choosing what runs needs services in the project file, not a Compose file")
	}

	// Find what each name refers to.
	owner := map[string]string{}
	for _, service := range enabled {
		for _, process := range service.Processes {
			owner[process.Name] = service.Name
		}
	}
	selected := map[string]bool{}
	for _, name := range selection.Only {
		switch {
		case m.Services.Get(name) != nil && m.Services.Get(name).IsEnabled():
			selected[name] = true
		case owner[name] != "":
			selected[owner[name]] = true
			resolved.Processes[owner[name]] = append(resolved.Processes[owner[name]], name)
		default:
			return nil, fmt.Errorf("there's no service or process named %q in the project file", name)
		}
	}
	// A whole sandbox chosen by name runs all of its processes.
	for _, name := range selection.Only {
		if service := m.Services.Get(name); service != nil && len(service.Processes) > 0 {
			delete(resolved.Processes, name)
		}
	}

	// Add what the chosen services depend on.
	var visit func(name string)
	visit = func(name string) {
		service := m.Services.Get(name)
		if service == nil {
			return
		}
		for _, dependency := range service.DependsOn {
			if !selected[dependency] {
				selected[dependency] = true
				delete(resolved.Processes, dependency)
				visit(dependency)
			}
		}
	}
	for _, name := range maps(selected) {
		visit(name)
	}
	for _, service := range enabled {
		if selected[service.Name] {
			resolved.Start = append(resolved.Start, service.Name)
		} else {
			resolved.Stop = append(resolved.Stop, service.Name)
		}
		if processes, ok := resolved.Processes[service.Name]; ok {
			// In manifest order, and only when it's not all of them.
			var ordered []string
			for _, process := range service.Processes {
				if slices.Contains(processes, process.Name) {
					ordered = append(ordered, process.Name)
				}
			}
			if len(ordered) == len(service.Processes) {
				delete(resolved.Processes, service.Name)
			} else {
				resolved.Processes[service.Name] = ordered
			}
		}
	}
	resolved.All = len(resolved.Stop) == 0 && len(resolved.Processes) == 0
	return resolved, nil
}

// maps returns the keys of a set, sorted, so that results don't depend on
// map order.
func maps(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Variables returns the shell assignments that pass the selection to the
// generated Compose file, for the given services. Names are validated by
// the manifest, so they're safe in a shell word.
func (r *Resolved) Variables(services ...string) []string {
	var assignments []string
	if r.Environment != "" {
		assignments = append(assignments, EnvironmentVariable+"="+r.Environment)
	}
	for _, service := range services {
		if processes, ok := r.Processes[service]; ok {
			assignments = append(assignments, SelectedVariable(service)+"='"+strings.Join(processes, " ")+"'")
		}
	}
	if r.running != nil {
		assignments = append(assignments, runningVariable+"='"+strings.Join(r.running, " ")+"'")
	}
	return assignments
}

// SelectedVariable is the variable that tells a sandbox which processes to
// start, read by the generated Compose file.
func SelectedVariable(service string) string {
	return selectedVariable + "_" + strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(service))
}

// portInCommand finds the ports that a command sets for its app: PORT=N,
// --port=N, --port N, or -p N.
var portInCommand = regexp.MustCompile(`(?:\bPORT=|--port[= ]|\s-p\s+)['"]?(\d{1,5})\b`)

// PortOwners returns, for a sandbox, which process listens on each of its
// container ports: the ports each process lists, and otherwise the ports
// that the processes' commands set. Ports that neither tells are left out.
func PortOwners(service *manifest.Service) map[uint16]string {
	owners := map[uint16]string{}
	declared := map[uint16]bool{}
	for _, port := range service.ParsedPorts() {
		declared[port.Container] = true
	}
	// Ports that processes list are theirs.
	for _, process := range service.Processes {
		for _, port := range process.ParsedPorts() {
			owners[port.Container] = process.Name
		}
	}
	// Otherwise, the ports that commands set.
	for _, process := range service.Processes {
		for _, match := range portInCommand.FindAllStringSubmatch(process.Command, -1) {
			port, err := strconv.ParseUint(match[1], 10, 16)
			if err != nil || !declared[uint16(port)] {
				continue
			}
			if _, taken := owners[uint16(port)]; !taken {
				owners[uint16(port)] = process.Name
			}
		}
	}
	return owners
}

// Runs reports whether a service's container port is used by what's
// chosen to run: the service starts, and the port isn't known to belong to
// a process that doesn't.
func (r *Resolved) Runs(service *manifest.Service, containerPort uint16) bool {
	if !slices.Contains(r.Start, service.Name) {
		return false
	}
	chosen, partial := r.Processes[service.Name]
	if !partial {
		return true
	}
	owner, known := PortOwners(service)[containerPort]
	return !known || slices.Contains(chosen, owner)
}

// WithEnvironmentArgs returns a command that adds the arguments for the
// environment chosen when the project starts ($OFFLOAD_ENVIRONMENT). In
// other environments, the command runs as it is. Names and arguments are
// validated as plain words, so they're safe in single quotes.
func WithEnvironmentArgs(command string, args manifest.EnvironmentArgs) string {
	if len(args) == 0 {
		return command
	}
	var out strings.Builder
	out.WriteString(`case "${` + EnvironmentVariable + `:-}" in` + "\n")
	for _, arg := range args {
		fmt.Fprintf(&out, "  '%s') offload_args='%s' ;;\n", arg.Name, arg.Args)
	}
	out.WriteString("  *) offload_args= ;;\nesac\n")
	out.WriteString("# shellcheck disable=SC2086\n")
	out.WriteString(strings.TrimRight(command, " \t\n") + " $offload_args")
	return out.String()
}

// Unsupported returns the chosen apps that list environments, but not the
// chosen one, so they run their own default.
func (r *Resolved) Unsupported(m *manifest.Manifest) []string {
	if r.Environment == "" {
		return nil
	}
	var names []string
	for _, service := range m.Services.Enabled() {
		if !slices.Contains(r.Start, service.Name) {
			continue
		}
		if len(service.Environments) > 0 {
			if _, ok := service.Environments.Get(r.Environment); !ok {
				names = append(names, service.Name)
			}
		}
		chosen, partial := r.Processes[service.Name]
		for _, process := range service.Processes {
			if partial && !slices.Contains(chosen, process.Name) {
				continue
			}
			if len(process.Environments) > 0 {
				if _, ok := process.Environments.Get(r.Environment); !ok {
					names = append(names, process.Name)
				}
			}
		}
	}
	return names
}

// Supports returns, for each service and process that lists environments,
// the ones it supports.
func Supports(m *manifest.Manifest) map[string][]string {
	supports := map[string][]string{}
	for _, service := range m.Services.Enabled() {
		if len(service.Environments) > 0 {
			supports[service.Name] = service.Environments.Names()
		}
		for _, process := range service.Processes {
			if len(process.Environments) > 0 {
				supports[process.Name] = process.Environments.Names()
			}
		}
	}
	return supports
}
