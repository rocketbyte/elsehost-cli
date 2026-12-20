// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/autoconfig"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/detect"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/doctor"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/stack"
)

// The types in this file define the --json output format. It's a contract
// with the desktop app, so fields may be added but never renamed or removed.

// jsonCheck is one check result.
type jsonCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// jsonReport is the output of "offload doctor --json".
type jsonReport struct {
	Server string      `json:"server"`
	OK     bool        `json:"ok"`
	Checks []jsonCheck `json:"checks"`
}

// jsonForward is one port forward.
type jsonForward struct {
	Name    string `json:"name"`
	Service string `json:"service,omitempty"`
	// Label names what listens on the port: the app's process in a
	// sandbox, or the service.
	Label      string `json:"label,omitempty"`
	LocalPort  uint16 `json:"localPort"`
	RemotePort uint16 `json:"remotePort"`
	URL        string `json:"url,omitempty"`
}

// jsonPlan is the output of "offload up --dry-run --json".
type jsonPlan struct {
	Server string `json:"server"`
	// Source is "existing" when offload.yml exists, or "generated" when
	// it will be created from detection.
	Source string `json:"source"`
	// Strategy is "manifest" for manifests that list services, "compose"
	// for manifests that run a Compose file, or "session" for
	// session-format project files.
	Strategy        string        `json:"strategy,omitempty"`
	ComposeFile     string        `json:"composeFile,omitempty"`
	RemoteDirectory string        `json:"remoteDirectory,omitempty"`
	Ignores         []string      `json:"ignores,omitempty"`
	Forwards        []jsonForward `json:"forwards"`
	Warnings        []string      `json:"warnings"`
	Running         bool          `json:"running"`
	ProjectFile     string        `json:"projectFile,omitempty"`
	Report          *jsonReport   `json:"report,omitempty"`
	// Manifest describes offload.yml, or the draft that will be created.
	Manifest *jsonManifest `json:"manifest,omitempty"`
	// Draft describes detection when offload.yml will be created.
	Draft *jsonDraft `json:"draft,omitempty"`
	// Selection is what runs on this computer, and in which environment.
	Selection *jsonSelection `json:"selection,omitempty"`
	// RegistryLogins are the hosts of private registries whose logins, from
	// the developer's npm configuration, are passed to the server for
	// installs.
	RegistryLogins []string `json:"registryLogins,omitempty"`
}

// jsonManifest describes a manifest.
type jsonManifest struct {
	File     string             `json:"file"`
	Exists   bool               `json:"exists"`
	Valid    bool               `json:"valid"`
	Problems []manifest.Problem `json:"problems"`
	Name     string             `json:"name,omitempty"`
	Compose  string             `json:"compose,omitempty"`
	Services []jsonService      `json:"services"`
	Hooks    []jsonHook         `json:"hooks"`
}

// jsonService describes a manifest service.
type jsonService struct {
	Name       string `json:"name"`
	Mode       string `json:"mode"`
	Enabled    bool   `json:"enabled"`
	Image      string `json:"image,omitempty"`
	Build      string `json:"build,omitempty"`
	WorkingDir string `json:"workingDir,omitempty"`
	Install    string `json:"install,omitempty"`
	Script     string `json:"script,omitempty"`
	// Environments are the arguments added to the script in each
	// environment it supports.
	Environments map[string]string `json:"environments,omitempty"`
	// Processes run side by side instead of Script.
	Processes []jsonProcess `json:"processes,omitempty"`
	Command   string        `json:"command,omitempty"`
	Ports     []jsonPort    `json:"ports"`
	DependsOn []string      `json:"dependsOn"`
	Once      bool          `json:"once,omitempty"`
}

// jsonProcess is a process of a script service.
type jsonProcess struct {
	Name       string `json:"name"`
	Command    string `json:"command"`
	WorkingDir string `json:"workingDir,omitempty"`
	// Ports are the ports the process lists, which the service's ports
	// include.
	Ports []jsonPort `json:"ports,omitempty"`
	// Environments are the arguments added to the command in each
	// environment it supports.
	Environments map[string]string `json:"environments,omitempty"`
}

// environmentsMap describes a command's arguments by environment.
func environmentsMap(args manifest.EnvironmentArgs) map[string]string {
	if len(args) == 0 {
		return nil
	}
	result := make(map[string]string, len(args))
	for _, arg := range args {
		result[arg.Name] = arg.Args
	}
	return result
}

// jsonPort is a service port.
type jsonPort struct {
	Local     uint16 `json:"local"`
	Container uint16 `json:"container"`
	// Declared is the local port in offload.yml, when the port was moved
	// to Local on this computer.
	Declared uint16 `json:"declared,omitempty"`
}

// toJSONPort describes a declared port, at its moved local port if it was
// moved.
func toJSONPort(port manifest.Port, moved localPorts) jsonPort {
	if to, ok := moved[port.Local]; ok {
		return jsonPort{Local: to, Container: port.Container, Declared: port.Local}
	}
	return jsonPort{Local: port.Local, Container: port.Container}
}

// jsonHook is a lifecycle hook.
type jsonHook struct {
	Phase   string `json:"phase"`
	Local   bool   `json:"local"`
	Command string `json:"command"`
}

// jsonGuess is a setting that detection assumed.
type jsonGuess struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// jsonDraft describes detection and the manifest drafted from it.
type jsonDraft struct {
	ComposeFile string            `json:"composeFile,omitempty"`
	Workspace   *detect.Workspace `json:"workspace,omitempty"`
	Apps        []detect.App      `json:"apps"`
	Services    []detect.Service  `json:"services"`
	Steps       []detect.Step     `json:"steps"`
	Guesses     []jsonGuess       `json:"guesses"`
	Notes       []string          `json:"notes"`
	Empty       bool              `json:"empty"`
	YAML        string            `json:"yaml"`
}

// toJSONManifest describes a manifest. m may be nil when it's invalid.
// moved are the ports moved on this computer.
func toJSONManifest(file string, exists bool, m *manifest.Manifest, problems error, moved localPorts) *jsonManifest {
	output := &jsonManifest{File: file, Exists: exists, Valid: problems == nil, Problems: manifest.Problems(problems),
		Services: []jsonService{}, Hooks: []jsonHook{}}
	if output.Problems == nil {
		output.Problems = []manifest.Problem{}
		if problems != nil {
			output.Problems = append(output.Problems, manifest.Problem{Message: problems.Error()})
		}
	}
	if m == nil {
		return output
	}
	output.Name, output.Compose = m.Name, m.Compose
	for _, service := range m.Services {
		entry := jsonService{
			Name:         service.Name,
			Mode:         string(service.Mode()),
			Enabled:      service.IsEnabled(),
			Image:        service.Image,
			WorkingDir:   service.WorkingDir,
			Install:      service.Install,
			Script:       service.Script,
			Environments: environmentsMap(service.Environments),
			Command:      service.Command,
			Ports:        []jsonPort{},
			DependsOn:    append([]string{}, service.DependsOn...),
			Once:         service.Once,
		}
		for _, process := range service.Processes {
			described := jsonProcess{Name: process.Name, Command: process.Command, WorkingDir: process.WorkingDir, Environments: environmentsMap(process.Environments)}
			for _, port := range process.ParsedPorts() {
				described.Ports = append(described.Ports, toJSONPort(port, moved))
			}
			entry.Processes = append(entry.Processes, described)
		}
		if service.Build != nil {
			entry.Build = service.Build.Context
		}
		for _, port := range service.ParsedPorts() {
			entry.Ports = append(entry.Ports, toJSONPort(port, moved))
		}
		output.Services = append(output.Services, entry)
	}
	phases := []struct {
		name  string
		hooks []manifest.Hook
	}{
		{"before_start", m.Hooks.BeforeStart},
		{"after_start", m.Hooks.AfterStart},
		{"before_stop", m.Hooks.BeforeStop},
		{"after_stop", m.Hooks.AfterStop},
	}
	for _, phase := range phases {
		for _, hook := range phase.hooks {
			output.Hooks = append(output.Hooks, jsonHook{Phase: phase.name, Local: hook.Local, Command: hook.Run})
		}
	}
	return output
}

// toJSONDraft describes detection and its draft.
func toJSONDraft(report *detect.Report, draft *detect.Draft, content []byte) *jsonDraft {
	output := &jsonDraft{
		ComposeFile: report.ComposeFile,
		Workspace:   report.Workspace,
		Apps:        report.Apps,
		Services:    report.Services,
		Steps:       report.Steps,
		Guesses:     []jsonGuess{},
		Notes:       append([]string{}, draft.Notes...),
		Empty:       draft.Empty,
		YAML:        string(content),
	}
	for _, field := range sortedKeys(draft.Guesses) {
		output.Guesses = append(output.Guesses, jsonGuess{Path: field, Reason: draft.Guesses[field]})
	}
	return output
}

// toJSONPlan converts an up result into its JSON form.
func toJSONPlan(result *upResult) *jsonPlan {
	folder := result.folder
	output := &jsonPlan{
		Server:      result.server,
		Source:      "existing",
		Running:     result.running,
		ProjectFile: folder.file,
		Forwards:    []jsonForward{},
		Warnings:    []string{},
	}
	if result.checks != nil {
		output.Report = toJSONReport(result.server, result.checks)
	}

	// Session-format files describe their forwards themselves.
	if result.summary != nil {
		output.Strategy = "session"
		for _, forward := range result.summary.forwards {
			output.Forwards = append(output.Forwards, toJSONForward(forward.name, "", forward.localPort, forward.remotePort))
		}
		return output
	}

	var m *manifest.Manifest
	if result.draft != nil {
		output.Source = "generated"
		output.Draft = toJSONDraft(result.report, result.draft, result.draftContent)
		m = result.draft.Manifest
	}
	var moved localPorts
	if result.prepared != nil {
		m, moved = result.prepared.manifest, result.prepared.moved
	}
	output.Manifest = toJSONManifest(folder.file, result.draft == nil, m, result.problems, moved)
	if m != nil && m.Compose == "" && result.problems == nil {
		output.Selection, _ = describeSelection(m, result.selection)
	}
	if m != nil {
		output.Strategy = "manifest"
		if m.Compose != "" {
			output.Strategy = "compose"
		}
	}
	if result.draft != nil && result.draft.Empty {
		output.Manifest.Valid = false
		output.Manifest.Problems = append(output.Manifest.Problems, manifest.Problem{
			Message: "Elsehost couldn't detect how to run this project: describe its services in " + manifest.DisplayName + "",
		})
	}

	if p := result.prepared; p != nil {
		output.ComposeFile = p.files.ComposeFile
		output.RemoteDirectory = p.plan.RemoteDirectory
		output.Ignores = p.plan.Ignores
		if p.registry != nil {
			output.RegistryLogins = p.registry.Hosts
		}
		output.Warnings = append(output.Warnings, p.plan.Warnings...)
		for _, forward := range p.plan.Forwards {
			label, shown := p.forwardLabel(forward)
			if !shown {
				continue
			}
			jsonForward := toJSONForward(forward.Name, forward.Service, forward.LocalPort, forward.RemotePort)
			jsonForward.Label = label
			output.Forwards = append(output.Forwards, jsonForward)
		}
	}
	return output
}

// forwardLabel names what listens at a forward (the app in a sandbox, when
// its command tells, or the service), and reports whether it's shown: ports
// of apps that aren't chosen to run are forwarded too, so that they work
// when those apps start, but they aren't listed.
func (p *prepared) forwardLabel(forward autoconfig.Forward) (string, bool) {
	service := p.effective.Services.Get(forward.Service)
	if service == nil {
		return forward.Service, true
	}
	container, ok := containerPort(service, forward.LocalPort)
	if !ok {
		return forward.Service, true
	}
	label := forward.Service
	if owner, known := stack.PortOwners(service)[container]; known {
		label = owner
	}
	return label, p.resolved == nil || p.resolved.Runs(service, container)
}

// containerPort returns the container port that a service publishes at a
// local port.
func containerPort(service *manifest.Service, local uint16) (uint16, bool) {
	for _, port := range service.ParsedPorts() {
		if port.Local == local {
			return port.Container, true
		}
	}
	return 0, false
}

// toJSONForward describes a forward.
func toJSONForward(name, service string, localPort, remotePort uint16) jsonForward {
	forward := jsonForward{Name: name, Service: service, LocalPort: localPort, RemotePort: remotePort}
	if localPort != 0 {
		forward.URL = fmt.Sprintf("http://localhost:%d", localPort)
	}
	return forward
}

// jsonError is printed instead of other output when a --json command fails.
type jsonError struct {
	Error string `json:"error"`
}

// statusName converts a check status to its JSON name.
func statusName(status doctor.Status) string {
	switch status {
	case doctor.StatusWarning:
		return "warning"
	case doctor.StatusError:
		return "error"
	default:
		return "ok"
	}
}

// toJSONReport converts a doctor report.
func toJSONReport(server string, report *doctor.Report) *jsonReport {
	result := &jsonReport{Server: server, OK: !report.HasErrors(), Checks: []jsonCheck{}}
	for _, check := range report.Results {
		result.Checks = append(result.Checks, jsonCheck{
			Name:   check.Name,
			Status: statusName(check.Status),
			Detail: check.Detail,
			Fix:    check.Fix,
		})
	}
	return result
}

// writeJSON writes a value as indented JSON.
func writeJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

// jsonFailure writes err as a JSON error object and returns a silent error so
// that the process still exits with a failure status.
func jsonFailure(out io.Writer, err error) error {
	writeJSON(out, jsonError{Error: err.Error()})
	return errSilent
}

// errSilent signals failure after the error has already been reported.
var errSilent = silentError{}

// silentError is an error whose message has already been printed.
type silentError struct{}

// Error implements error.
func (silentError) Error() string { return "" }
