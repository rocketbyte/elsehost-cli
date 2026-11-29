// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v4"
)

// ConfigFileName is the name of the file that customizes detection. It's
// meant to be committed, so that everyone on a team runs the project the
// same way.
const ConfigFileName = "offload.config.yml"

// ConfigVersion is the current configuration format version.
const ConfigVersion = 1

// Source values select how a project runs.
const (
	// SourceAuto uses a Compose file when there is one, and detection
	// otherwise.
	SourceAuto = "auto"
	// SourceCompose always uses the Compose file.
	SourceCompose = "compose"
	// SourceDetect always uses detection, even if there's a Compose file.
	SourceDetect = "detect"
)

// Config customizes how a project runs. Every field is optional: detection
// fills in whatever isn't set.
type Config struct {
	// Version is the configuration format version.
	Version int `yaml:"version" json:"version"`
	// Source selects how the project runs: "auto" (the default), "compose",
	// or "detect".
	Source string `yaml:"source,omitempty" json:"source,omitempty"`
	// Detect controls whether detected apps are included. When false, only
	// the apps listed here run.
	Detect *bool `yaml:"detect,omitempty" json:"detect,omitempty"`
	// Apps customize detected apps (by name) or add new ones.
	Apps map[string]AppConfig `yaml:"apps,omitempty" json:"apps,omitempty"`
	// Services customize detected services (by name) or add new ones.
	Services map[string]ServiceConfig `yaml:"services,omitempty" json:"services,omitempty"`
	// Ignore lists extra paths that aren't synced to the server.
	Ignore []string `yaml:"ignore,omitempty" json:"ignore,omitempty"`
}

// AppConfig customizes an app.
type AppConfig struct {
	// Enabled turns the app off when false.
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	// Path is the app's folder, relative to the project root. Required for
	// new apps.
	Path string `yaml:"path,omitempty" json:"path,omitempty"`
	// Image is the container image to run the app in.
	Image string `yaml:"image,omitempty" json:"image,omitempty"`
	// Dockerfile builds the app's image from a Dockerfile instead,
	// relative to the project root.
	Dockerfile string `yaml:"dockerfile,omitempty" json:"dockerfile,omitempty"`
	// WorkingDir is the folder the command runs in, relative to the project
	// root. It defaults to Path.
	WorkingDir string `yaml:"workingDir,omitempty" json:"workingDir,omitempty"`
	// Install is the command that installs dependencies. An empty string
	// turns installing off.
	Install *string `yaml:"install,omitempty" json:"install,omitempty"`
	// Command is the command that starts the app.
	Command string `yaml:"command,omitempty" json:"command,omitempty"`
	// Port is the port the app listens on. Zero means it doesn't serve
	// anything.
	Port *int `yaml:"port,omitempty" json:"port,omitempty"`
	// LocalPort is the port to open it at on this computer. It defaults to
	// Port.
	LocalPort int `yaml:"localPort,omitempty" json:"localPort,omitempty"`
	// Env sets extra environment variables. Values are passed as they are;
	// Compose variable references are not expanded.
	Env map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
	// Uses lists the services the app connects to (it waits for them to
	// start). It replaces the detected list.
	Uses []string `yaml:"uses,omitempty" json:"uses,omitempty"`
}

// ServiceConfig customizes a supporting service.
type ServiceConfig struct {
	// Enabled turns the service off when false.
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	// Kind is the service kind ("postgres", "mysql", "redis", or "mongo").
	// Required for new services.
	Kind string `yaml:"kind,omitempty" json:"kind,omitempty"`
	// Image replaces the default image, for example to use another version.
	Image string `yaml:"image,omitempty" json:"image,omitempty"`
	// LocalPort, when set, makes the service reachable at this port on this
	// computer (for database tools). By default, only the project's apps can
	// reach it.
	LocalPort int `yaml:"localPort,omitempty" json:"localPort,omitempty"`
}

// LoadConfig reads the configuration file in directory. A missing file
// yields an empty configuration and false.
func LoadConfig(directory string) (*Config, bool, error) {
	data, err := os.ReadFile(filepath.Join(directory, ConfigFileName))
	if errors.Is(err, os.ErrNotExist) {
		return &Config{Version: ConfigVersion}, false, nil
	} else if err != nil {
		return nil, false, fmt.Errorf("unable to read %s: %w", ConfigFileName, err)
	}
	config, err := ParseConfig(data)
	if err != nil {
		return nil, true, err
	}
	return config, true, nil
}

// ParseConfig parses and validates configuration. Unknown fields are errors,
// so that typos don't go unnoticed.
func ParseConfig(data []byte) (*Config, error) {
	if len(data) > maxFileSize {
		return nil, fmt.Errorf("%s is too large", ConfigFileName)
	}
	config := &Config{}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(config); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %w", ConfigFileName, err)
	}
	if config.Version == 0 {
		config.Version = ConfigVersion
	}
	if err := config.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", ConfigFileName, err)
	}
	return config, nil
}

// Validate checks the configuration for errors.
func (c *Config) Validate() error {
	if c.Version != ConfigVersion {
		return fmt.Errorf("unsupported version %d (this version of Offload reads version %d)", c.Version, ConfigVersion)
	}
	switch c.Source {
	case "", SourceAuto, SourceCompose, SourceDetect:
	default:
		return fmt.Errorf("source must be %q, %q, or %q", SourceAuto, SourceCompose, SourceDetect)
	}
	for name, app := range c.Apps {
		if err := app.validate(name); err != nil {
			return fmt.Errorf("apps.%s: %w", name, err)
		}
	}
	for name, service := range c.Services {
		if err := service.validate(name); err != nil {
			return fmt.Errorf("services.%s: %w", name, err)
		}
	}
	for _, ignore := range c.Ignore {
		if strings.TrimSpace(ignore) == "" || strings.ContainsAny(ignore, "\x00\n") {
			return fmt.Errorf("invalid ignore pattern %q", ignore)
		}
	}
	return nil
}

// validate checks an app's configuration.
func (a *AppConfig) validate(name string) error {
	if ServiceName(name) != name || reservedNames[name] {
		return errors.New("names must use lowercase letters, digits, dashes, and underscores (and \"install\" is reserved)")
	}
	for field, value := range map[string]string{"path": a.Path, "workingDir": a.WorkingDir, "dockerfile": a.Dockerfile} {
		if value != "" && !validRelativePath(value) {
			return fmt.Errorf("%s must be a path inside the project, such as \"apps/web\"", field)
		}
	}
	if a.Image != "" && !imageReferencePattern.MatchString(a.Image) {
		return fmt.Errorf("invalid image %q", a.Image)
	}
	if a.Image != "" && a.Dockerfile != "" {
		return errors.New("set image or dockerfile, not both")
	}
	if strings.ContainsRune(a.Command, 0) || a.Install != nil && strings.ContainsRune(*a.Install, 0) {
		return errors.New("commands can't contain NUL characters")
	}
	if a.Port != nil && *a.Port != 0 && !validPort(*a.Port) {
		return fmt.Errorf("invalid port %d", *a.Port)
	}
	if a.LocalPort != 0 && !validPort(a.LocalPort) {
		return fmt.Errorf("invalid localPort %d", a.LocalPort)
	}
	for key, value := range a.Env {
		if !envNamePattern.MatchString(key) {
			return fmt.Errorf("invalid environment variable name %q", key)
		}
		if strings.ContainsRune(value, 0) {
			return fmt.Errorf("environment variable %s contains a NUL character", key)
		}
	}
	for _, use := range a.Uses {
		if ServiceName(use) != use {
			return fmt.Errorf("invalid service name %q in uses", use)
		}
	}
	return nil
}

// validate checks a service's configuration.
func (s *ServiceConfig) validate(name string) error {
	if ServiceName(name) != name || reservedNames[name] {
		return errors.New("names must use lowercase letters, digits, dashes, and underscores")
	}
	if s.Kind != "" && serviceKindFor(s.Kind) == nil {
		return fmt.Errorf("unknown kind %q (use postgres, mysql, redis, or mongo)", s.Kind)
	}
	if s.Image != "" && !imageReferencePattern.MatchString(s.Image) {
		return fmt.Errorf("invalid image %q", s.Image)
	}
	if s.LocalPort != 0 && !validPort(s.LocalPort) {
		return fmt.Errorf("invalid localPort %d", s.LocalPort)
	}
	return nil
}

// validRelativePath indicates whether a path is relative and stays inside the
// project.
func validRelativePath(value string) bool {
	value = strings.ReplaceAll(value, "\\", "/")
	if strings.HasPrefix(value, "/") || strings.Contains(value, ":") || strings.ContainsAny(value, "\x00\n") {
		return false
	}
	clean := path.Clean(value)
	return clean != ".." && !strings.HasPrefix(clean, "../")
}

// serviceKindFor returns the service kind with the given name.
func serviceKindFor(kind string) *serviceKind {
	for i := range serviceKinds {
		if serviceKinds[i].kind == kind {
			return &serviceKinds[i]
		}
	}
	return nil
}

// UseCompose decides whether a project with the given configuration runs
// from its Compose file. It's an error to require a Compose file that
// doesn't exist.
func (c *Config) UseCompose(composeFile string) (bool, error) {
	switch c.Source {
	case SourceCompose:
		if composeFile == "" {
			return false, fmt.Errorf("%s says source: compose, but there's no compose.yaml", ConfigFileName)
		}
		return true, nil
	case SourceDetect:
		return false, nil
	default:
		return composeFile != "", nil
	}
}

// Apply customizes a detection report with the configuration, recording what
// changed as steps. Disabled apps and services are removed. It returns an
// error if the result is inconsistent (for example, an app uses a service
// that doesn't exist).
func (r *Report) Apply(config *Config) error {
	if config == nil {
		return nil
	}
	step := func(level StepLevel, format string, arguments ...any) {
		r.Steps = append(r.Steps, Step{Level: level, Message: ConfigFileName + ": " + fmt.Sprintf(format, arguments...)})
	}

	// Apps.
	detected := make(map[string]int, len(r.Apps))
	for i, app := range r.Apps {
		detected[app.Name] = i
	}
	apps := r.Apps
	onlyListed := config.Detect != nil && !*config.Detect
	if onlyListed {
		step(StepInfo, "detect is off, so only the apps listed here run.")
	}
	names := sortedKeys(config.Apps)
	for _, name := range names {
		override := config.Apps[name]
		index, exists := detected[name]
		if !exists {
			if override.Enabled != nil && !*override.Enabled {
				continue
			}
			if override.Command == "" && override.Dockerfile == "" {
				return fmt.Errorf("%s: apps.%s isn't a detected app, so it needs a command (or a dockerfile)", ConfigFileName, name)
			}
			if override.Image == "" && override.Dockerfile == "" {
				return fmt.Errorf("%s: apps.%s needs an image or a dockerfile", ConfigFileName, name)
			}
			app := App{Name: name, Path: ".", Language: "custom", Confidence: ConfidenceHigh, Reasons: []string{"defined in " + ConfigFileName}, Env: map[string]string{}}
			if override.Dockerfile != "" {
				app.Language = "docker"
			}
			override.applyTo(&app)
			apps = append(apps, app)
			step(StepFound, "added app %q.", name)
			continue
		}
		if override.Enabled != nil && !*override.Enabled {
			step(StepSkip, "app %q is turned off.", name)
			apps[index].Name = "" // Removed below.
			continue
		}
		changes := override.applyTo(&apps[index])
		// Settings spelled out in the configuration aren't guesses anymore.
		if override.Port != nil || override.Command != "" {
			apps[index].Confidence = ConfidenceHigh
			r.dropGuessWarning(name)
		}
		if len(changes) > 0 {
			apps[index].Confidence = ConfidenceHigh
			apps[index].Reasons = append(apps[index].Reasons, "customized in "+ConfigFileName)
			step(StepInfo, "app %q: set %s.", name, strings.Join(changes, ", "))
		}
	}
	r.Apps = r.Apps[:0:0]
	for _, app := range apps {
		if _, listed := config.Apps[app.Name]; onlyListed && !listed {
			continue
		}
		if app.Name != "" {
			r.Apps = append(r.Apps, app)
		}
	}

	// Services.
	serviceIndex := make(map[string]int)
	for i, service := range r.Services {
		serviceIndex[service.Name] = i
	}
	removed := make(map[string]bool)
	for _, name := range sortedKeys(config.Services) {
		override := config.Services[name]
		index, exists := serviceIndex[name]
		if override.Enabled != nil && !*override.Enabled {
			if exists {
				removed[name] = true
				step(StepSkip, "service %q is turned off.", name)
			}
			continue
		}
		if !exists {
			kind := serviceKindFor(override.Kind)
			if kind == nil {
				return fmt.Errorf("%s: services.%s isn't a detected service, so it needs a kind", ConfigFileName, name)
			}
			r.Services = append(r.Services, Service{
				Name:        name,
				Kind:        kind.kind,
				Reason:      "defined in " + ConfigFileName,
				EnvVars:     []string{},
				credentials: kind.defaults,
				overrides:   map[string]string{},
			})
			index = len(r.Services) - 1
			serviceIndex[name] = index
			step(StepFound, "added service %q (%s).", name, kind.title)
		}
		service := &r.Services[index]
		if override.Kind != "" && override.Kind != service.Kind {
			return fmt.Errorf("%s: services.%s is a detected %s service; its kind can't change", ConfigFileName, name, service.Kind)
		}
		if override.Image != "" {
			service.Image = override.Image
			step(StepInfo, "service %q uses image %s.", name, override.Image)
		}
		if override.LocalPort != 0 {
			service.LocalPort = override.LocalPort
			step(StepInfo, "service %q is reachable at localhost:%d.", name, override.LocalPort)
		}
	}
	var services []Service
	for _, service := range r.Services {
		if !removed[service.Name] {
			services = append(services, service)
		}
	}
	r.Services = services
	if r.Services == nil {
		r.Services = []Service{}
	}

	// Make sure apps only use services that exist.
	exists := make(map[string]bool, len(r.Services))
	for _, service := range r.Services {
		exists[service.Name] = true
	}
	for i := range r.Apps {
		var uses []string
		for _, use := range r.Apps[i].Uses {
			if exists[use] {
				uses = append(uses, use)
			} else if !removed[use] {
				return fmt.Errorf("%s: app %q uses %q, which isn't a service", ConfigFileName, r.Apps[i].Name, use)
			}
		}
		r.Apps[i].Uses = uses
	}

	// Ignores.
	for _, ignore := range config.Ignore {
		r.Ignores = append(r.Ignores, ignore)
	}

	sort.Slice(r.Apps, func(i, j int) bool { return r.Apps[i].Name < r.Apps[j].Name })
	sort.Slice(r.Services, func(i, j int) bool { return r.Services[i].Name < r.Services[j].Name })
	return nil
}

// dropGuessWarning removes the "check this" warning for an app.
func (r *Report) dropGuessWarning(name string) {
	steps := r.Steps[:0]
	for _, step := range r.Steps {
		if step.Level != StepWarn || !strings.HasPrefix(step.Message, name+": check this:") {
			steps = append(steps, step)
		}
	}
	r.Steps = steps
}

// applyTo applies an app's configuration and returns the names of the fields
// that changed.
func (a *AppConfig) applyTo(app *App) []string {
	var changes []string
	set := func(field string, target *string, value string) {
		if value != "" && value != *target {
			*target = value
			changes = append(changes, field)
		}
	}
	set("path", &app.Path, a.Path)
	if a.Path != "" && a.WorkingDir == "" && app.WorkingDir == "" {
		app.WorkingDir = a.Path
	}
	set("workingDir", &app.WorkingDir, a.WorkingDir)
	if a.Image != "" {
		app.Dockerfile = ""
	}
	set("image", &app.Image, a.Image)
	if a.Dockerfile != "" {
		app.Image = ""
		app.Language = "docker"
	}
	set("dockerfile", &app.Dockerfile, a.Dockerfile)
	if a.Install != nil && *a.Install != app.Install {
		app.Install = *a.Install
		changes = append(changes, "install")
	}
	set("command", &app.Command, a.Command)
	if a.Port != nil && *a.Port != app.Port {
		app.Port = *a.Port
		changes = append(changes, "port")
		if app.Port != 0 && app.Env != nil {
			if _, ok := app.Env["PORT"]; ok {
				app.Env["PORT"] = fmt.Sprint(app.Port)
			}
		}
	}
	if a.LocalPort != 0 {
		app.LocalPort = a.LocalPort
		changes = append(changes, "localPort")
	}
	if len(a.Env) > 0 {
		if app.Env == nil {
			app.Env = make(map[string]string)
		}
		for _, key := range sortedKeys(a.Env) {
			app.Env[key] = a.Env[key]
		}
		changes = append(changes, "env")
	}
	if a.Uses != nil {
		app.Uses = append([]string(nil), a.Uses...)
		changes = append(changes, "uses")
	}
	if app.WorkingDir == "" {
		app.WorkingDir = app.Path
	}
	return changes
}

// sortedKeys returns a map's keys in order.
func sortedKeys[V any](items map[string]V) []string {
	keys := make([]string, 0, len(items))
	for key := range items {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// ConfigFromReport builds a configuration that spells out everything that
// detection found, as a starting point for customization.
func ConfigFromReport(report *Report) *Config {
	config := &Config{Version: ConfigVersion, Apps: map[string]AppConfig{}, Services: map[string]ServiceConfig{}}
	for _, app := range report.Apps {
		install := app.Install
		port := app.Port
		entry := AppConfig{
			Path:       app.Path,
			Image:      app.Image,
			Dockerfile: app.Dockerfile,
			Command:    app.Command,
			Port:       &port,
		}
		if app.WorkingDir != app.Path {
			entry.WorkingDir = app.WorkingDir
		}
		if app.Language != "docker" && (app.InstallDir == "" || app.InstallDir == app.Path) {
			entry.Install = &install
		}
		config.Apps[app.Name] = entry
	}
	for _, service := range report.Services {
		config.Services[service.Name] = ServiceConfig{Kind: service.Kind}
	}
	return config
}

// Marshal renders the configuration as commented YAML.
func (c *Config) Marshal() ([]byte, error) {
	body, err := marshalYAML(c)
	if err != nil {
		return nil, err
	}
	header := `# Customizes how Offload runs this project. Commit it so that everyone runs
# the project the same way. Anything not set here is detected automatically.
#
#   source:  auto (Compose file if there is one, otherwise detect), compose,
#            or detect
#   detect:  false to run only the apps listed below
#   apps:    per app: enabled, path, image or dockerfile, workingDir,
#            install (empty to skip), command, port, localPort, env, uses
#   services: per database or cache: enabled, kind (postgres, mysql, redis,
#            mongo), image, localPort (to reach it from this computer)
#   ignore:  extra paths that aren't synced to the server
#
# Run "offload detect" to see what Offload finds and why.
`
	return append([]byte(header), body...), nil
}
