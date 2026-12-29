// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package stack

import (
	"bytes"
	"fmt"
	"path"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/manifest"
)

// scriptCapabilities are the only capabilities script services keep. The
// entrypoint starts as root with just enough to read the project (synced
// files are private to their owner) and switch to the project owner's user,
// which discards them.
var scriptCapabilities = []string{"DAC_READ_SEARCH", "SETUID", "SETGID"}

// Health check defaults, tuned for development: dependents start soon after
// a service is ready, and slow first starts (database initialization) have
// a couple of minutes.
const (
	defaultHealthInterval    = "2s"
	defaultHealthTimeout     = "5s"
	defaultHealthRetries     = 60
	defaultHealthStartPeriod = "5s"
)

// Health check defaults with Docker Engine 25 or later, which can check often
// only until a service is ready. Dependents start as soon as with the defaults
// above, and then a check (which starts a process in the container, and which
// databases log as a connection) runs far less often.
const (
	readyHealthInterval    = "30s"
	readyHealthRetries     = 3
	readyHealthStartPeriod = 2 * time.Minute
)

// Limits for each container's log, which Docker otherwise keeps in full for
// as long as the container exists.
const (
	logMaxSize = "10m"
	logMaxFile = "3"
)

// composeFile is a Compose file. Fields are in the order they're written.
type composeFile struct {
	Name     string              `yaml:"name"`
	Services *yaml.Node          `yaml:"services"`
	Volumes  map[string]struct{} `yaml:"volumes,omitempty"`
}

// composeService is a Compose service.
type composeService struct {
	Image       string                       `yaml:"image,omitempty"`
	Build       *composeBuild                `yaml:"build,omitempty"`
	Init        bool                         `yaml:"init,omitempty"`
	User        string                       `yaml:"user,omitempty"`
	WorkingDir  string                       `yaml:"working_dir,omitempty"`
	Entrypoint  []string                     `yaml:"entrypoint,omitempty"`
	Command     any                          `yaml:"command,omitempty"`
	EnvFile     []string                     `yaml:"env_file,omitempty"`
	Environment map[string]string            `yaml:"environment,omitempty"`
	Ports       []string                     `yaml:"ports,omitempty"`
	Volumes     []string                     `yaml:"volumes,omitempty"`
	DependsOn   map[string]composeDependency `yaml:"depends_on,omitempty"`
	Healthcheck *composeHealthcheck          `yaml:"healthcheck,omitempty"`
	CPUs        float64                      `yaml:"cpus,omitempty"`
	MemLimit    string                       `yaml:"mem_limit,omitempty"`
	Restart     string                       `yaml:"restart,omitempty"`
	SecurityOpt []string                     `yaml:"security_opt,omitempty"`
	CapDrop     []string                     `yaml:"cap_drop,omitempty"`
	CapAdd      []string                     `yaml:"cap_add,omitempty"`
	Labels      map[string]string            `yaml:"labels,omitempty"`
	Logging     *composeLogging              `yaml:"logging,omitempty"`
}

// composeLogging is a Compose logging section.
type composeLogging struct {
	Driver  string            `yaml:"driver"`
	Options map[string]string `yaml:"options"`
}

// composeBuild is a Compose build section.
type composeBuild struct {
	Context    string            `yaml:"context"`
	Dockerfile string            `yaml:"dockerfile,omitempty"`
	Target     string            `yaml:"target,omitempty"`
	Args       map[string]string `yaml:"args,omitempty"`
}

// composeDependency is a depends_on entry.
type composeDependency struct {
	Condition string `yaml:"condition"`
}

// composeHealthcheck is a Compose health check.
type composeHealthcheck struct {
	Test          []string `yaml:"test"`
	Interval      string   `yaml:"interval"`
	Timeout       string   `yaml:"timeout"`
	Retries       int      `yaml:"retries"`
	StartPeriod   string   `yaml:"start_period"`
	StartInterval string   `yaml:"start_interval,omitempty"`
}

// buildCompose generates the Compose file for a manifest's enabled services.
// projectSource is the project root relative to the Compose file ("." or
// ".."). It reports whether any service runs a script, and so needs the
// entrypoint.
//
// Services are hardened for development use: ports are published only on
// the server's loopback interface (Offload forwards them to this computer
// over SSH), script services run as the owner of the project folder with
// almost no capabilities, and privilege escalation is disabled everywhere.
func buildCompose(m *manifest.Manifest, projectName, projectSource, entrypoint string, options Options) ([]byte, bool, error) {
	eject, registryLogins := options.Eject, options.RegistryLogins && !options.Eject
	file := composeFile{Name: projectName, Services: &yaml.Node{Kind: yaml.MappingNode}}
	enabled := m.Services.Enabled()
	if len(enabled) == 0 {
		return nil, false, fmt.Errorf("every service is disabled, so there's nothing to run")
	}

	usesScripts := false
	for _, service := range enabled {
		definition := composeService{
			Restart:     "unless-stopped",
			SecurityOpt: []string{"no-new-privileges:true"},
			Labels:      map[string]string{"dev.offload.service": service.Name},
			Environment: map[string]string{},
			Logging: &composeLogging{
				Driver:  "json-file",
				Options: map[string]string{"max-size": logMaxSize, "max-file": logMaxFile},
			},
		}
		if service.Once {
			definition.Restart = "no"
		}
		if service.Image != "" {
			definition.Image = service.Image
		}
		if build := service.Build; build != nil {
			definition.Build = &composeBuild{
				Context:    projectRelative(projectSource, manifest.ProjectPath(build.Context)),
				Dockerfile: build.Dockerfile,
				Target:     build.Target,
				Args:       escapeMap(build.Args),
			}
		}

		if service.Mode() == manifest.ModeScript {
			usesScripts = true
			scriptService(&definition, service, projectSource, entrypoint)
			if registryLogins && service.Install != "" {
				// Read-only, and read by the install only (see the
				// entrypoint). The server's home folder is the one of the
				// user that runs Compose.
				definition.Volumes = append(definition.Volumes,
					"${HOME}/"+RegistryConfigOnServer(projectName)+":"+RegistryConfigInContainer+":ro")
				definition.Environment[registryConfigVariable] = RegistryConfigInContainer
			}
			// The environment and the processes to start are chosen on
			// each start, so they're read from the variables that
			// "offload up" sets (see Resolved.Variables).
			if len(m.Environments) > 0 {
				definition.Environment[EnvironmentVariable] = "${" + EnvironmentVariable + ":-" + m.Environments.Default() + "}"
			}
			if len(service.Processes) > 0 {
				definition.Environment[selectedVariable] = "${" + SelectedVariable(service.Name) + ":-}"
			}
			if usesAnything(m) {
				definition.Environment[runningVariable] = "${" + runningVariable + ":-}"
			}
		} else if service.Command != "" {
			definition.Command = escape(service.Command)
		}

		for _, file := range service.EnvFile {
			// The short syntax works with every Compose version; callers check
			// that the files exist before starting.
			definition.EnvFile = append(definition.EnvFile, projectRelative(projectSource, manifest.ProjectPath(file)))
		}
		for key, value := range service.Env {
			definition.Environment[key] = escape(value)
		}
		if len(definition.Environment) == 0 {
			definition.Environment = nil
		}
		for _, port := range service.ParsedPorts() {
			definition.Ports = append(definition.Ports, fmt.Sprintf("127.0.0.1:%d:%d", port.Local, port.Container))
		}
		for _, volume := range service.ParsedVolumes() {
			mode := ""
			if volume.ReadOnly {
				mode = ":ro"
			}
			if volume.Name != "" {
				if file.Volumes == nil {
					file.Volumes = map[string]struct{}{}
				}
				file.Volumes[volume.Name] = struct{}{}
				definition.Volumes = append(definition.Volumes, volume.Name+":"+volume.Target+mode)
			} else {
				definition.Volumes = append(definition.Volumes, projectRelative(projectSource, volume.Source)+":"+volume.Target+mode)
			}
		}
		for _, dependency := range service.DependsOn {
			if definition.DependsOn == nil {
				definition.DependsOn = map[string]composeDependency{}
			}
			definition.DependsOn[dependency] = composeDependency{Condition: dependencyCondition(m.Services.Get(dependency))}
		}
		if check := service.Healthcheck; check != nil {
			definition.Healthcheck = healthcheck(check, options.StartInterval)
		}

		if resources := service.Resources; resources != nil {
			definition.CPUs = resources.CPUs
			definition.MemLimit = strings.ToLower(resources.Memory)
		}

		value := &yaml.Node{}
		if err := value.Encode(&definition); err != nil {
			return nil, false, fmt.Errorf("unable to generate service %q: %w", service.Name, err)
		}
		file.Services.Content = append(file.Services.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: service.Name}, value)
	}

	var body bytes.Buffer
	encoder := yaml.NewEncoder(&body)
	encoder.SetIndent(2)
	if err := encoder.Encode(&file); err != nil {
		return nil, false, fmt.Errorf("unable to generate the Compose file: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, false, fmt.Errorf("unable to generate the Compose file: %w", err)
	}
	header := "# Generated by Offload from offload.yml, and rewritten on every \"offload up\".\n" +
		"# Don't edit it: change offload.yml instead.\n\n"
	if eject {
		header = "# Created by \"eh eject\" from elsehost.yaml. This file is yours: edit it\n" +
			"# freely. Script services mount the project at /workspace, and\n" +
			"# " + EjectedEntrypoint + " runs their commands as the folder's owner.\n\n"
	}
	return append([]byte(header), body.Bytes()...), usesScripts, nil
}

// healthcheck returns a service's health check. An interval that the manifest
// sets applies all the time, as written; otherwise, with startInterval, the
// service is checked often only until it's ready.
func healthcheck(check *manifest.Healthcheck, startInterval bool) *composeHealthcheck {
	result := &composeHealthcheck{
		Test:        []string{"CMD-SHELL", escape(check.Test)},
		Interval:    orDefault(check.Interval, defaultHealthInterval),
		Timeout:     orDefault(check.Timeout, defaultHealthTimeout),
		Retries:     defaultHealthRetries,
		StartPeriod: orDefault(check.StartPeriod, defaultHealthStartPeriod),
	}
	if startInterval && check.Interval == "" {
		result.Interval, result.StartInterval = readyHealthInterval, defaultHealthInterval
		result.Retries = readyHealthRetries
		// Checks are only frequent during the start period, so a shorter
		// one would delay the dependents of a service that starts slowly.
		// The period ends early, once the service is ready.
		if period, err := time.ParseDuration(check.StartPeriod); err != nil || period < readyHealthStartPeriod {
			result.StartPeriod = readyHealthStartPeriod.String()
		}
	}
	if check.Retries > 0 {
		result.Retries = check.Retries
	}
	return result
}

// scriptService configures a service that runs a script in a toolchain
// container: the project is mounted, the entrypoint drops privileges and
// runs the install and setup steps, and the script runs last.
func scriptService(definition *composeService, service *manifest.Service, projectSource, entrypoint string) {
	workingDir := path.Join(workspace, manifest.ProjectPath(orDefault(service.WorkingDir, ".")))
	home := path.Join(workspace, Home)

	definition.Init = true
	definition.WorkingDir = workingDir
	definition.Entrypoint = []string{"/bin/sh", path.Join(workspace, entrypoint)}
	command := make([]string, 0, len(service.Before)+1)
	for _, step := range service.Before {
		command = append(command, escape(step))
	}
	if len(service.Processes) > 0 {
		// The entrypoint runs the setup steps, then hands the processes
		// to process-compose with their generated configuration.
		definition.Command = command
		definition.Environment["OFFLOAD_PROCESSES"] = path.Join(workspace, processesConfig(service.Name))
	} else {
		definition.Command = append(command, escape(appCommand(nil, service.Uses, service.Script, service.Environments)))
	}
	definition.Volumes = append(definition.Volumes, projectSource+":"+workspace)
	definition.Environment["HOME"] = home
	definition.Environment["OFFLOAD_SERVICE"] = service.Name
	if service.Install != "" {
		definition.Environment["OFFLOAD_INSTALL"] = escape(service.Install)
		definition.Environment["OFFLOAD_INSTALL_FILES"] = escape(strings.Join(service.InstallWatch, "\n"))
	}
	if service.User == manifest.UserRoot {
		// Root keeps Docker's default capabilities, so that it can do what
		// root is usually asked to do in a container (such as installing
		// packages).
		definition.Environment["OFFLOAD_USER"] = manifest.UserRoot
		return
	}
	definition.CapDrop = []string{"ALL"}
	definition.CapAdd = scriptCapabilities
}

// dependencyCondition is how long a dependent waits for a service: until a
// one-off task succeeds, until a service with a health check is healthy, or
// until any other service starts.
func dependencyCondition(target *manifest.Service) string {
	switch {
	case target == nil:
		return "service_started"
	case target.Once:
		return "service_completed_successfully"
	case target.Healthcheck != nil:
		return "service_healthy"
	default:
		return "service_started"
	}
}

// projectRelative returns a project path relative to the Compose file, given
// the project root relative to the Compose file.
func projectRelative(projectSource, projectPath string) string {
	if projectPath == "." || projectPath == "" {
		return projectSource
	}
	if projectSource == "." {
		return "./" + projectPath
	}
	return projectSource + "/" + projectPath
}

// escape escapes "$" so that Compose passes values through literally instead
// of interpolating variables.
func escape(value string) string {
	return strings.ReplaceAll(value, "$", "$$")
}

// escapeMap escapes every value in a map.
func escapeMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	escaped := make(map[string]string, len(values))
	for key, value := range values {
		escaped[key] = escape(value)
	}
	return escaped
}

// orDefault returns value, or fallback if value is empty.
func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
