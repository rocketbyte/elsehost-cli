// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package manifest defines elsehost.yaml, the project manifest: a file that the
// project's developers own and commit, describing how the project runs on a
// server. A manifest either lists services (scripts run in toolchain
// containers, ready-made images, or images built from a Dockerfile) or points
// at a Compose file, and can declare lifecycle hooks and sync settings.
//
// This package only defines, reads, validates, and writes manifests. It
// doesn't inspect projects (see the detect package) or decide how services
// run on a server (see the stack package).
package manifest

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sort"

	"go.yaml.in/yaml/v4"

	"github.com/rocketbyte/offload-runtime/pkg/project"
)

const (
	// FileName is the name given to new manifests, at the project root.
	// Projects from before the CLI was called eh have offload.yml, which is
	// still read: Find returns the name a project uses.
	FileName = project.DefaultConfigurationFileName
	// Version is the manifest version this package reads and writes.
	Version = 1
	// maxSize is the largest manifest accepted, which keeps parsing cheap
	// and bounded.
	maxSize = 1 << 20
)

// DisplayName is the name of the project's manifest file, for messages. The
// CLI works on one project per run, and sets it when it opens the project.
var DisplayName = FileName

// Find returns the name of the manifest file in directory, such as
// elsehost.yaml or offload.yml, or FileName when there's none. A directory
// with both an elsehost and an offload file is an error.
func Find(directory string) (string, error) {
	return project.ConfigurationFileName(directory)
}

// Manifest is a parsed elsehost.yaml.
type Manifest struct {
	// Version is the manifest format version.
	Version int `yaml:"version"`
	// Name is the project name, used for the Compose project and the
	// project's folder on the server. If empty, it's derived from the
	// project folder's name.
	Name string `yaml:"name,omitempty"`
	// Compose is a Compose file to run instead of Services.
	Compose string `yaml:"compose,omitempty"`
	// Environments are the environments that developers choose from when
	// they start the project (such as development and production), the
	// default first, with the variables that apps get in each. Script
	// services get the chosen one in $OFFLOAD_ENVIRONMENT.
	Environments Environments `yaml:"environments,omitempty"`
	// Hooks are commands run at points in the project's lifecycle.
	Hooks Hooks `yaml:"hooks,omitempty"`
	// Sync configures file synchronization.
	Sync Sync `yaml:"sync,omitempty"`
	// Services are the project's services, in the order they're declared.
	Services Services `yaml:"services,omitempty"`
}

// Hooks are lifecycle commands. Start hooks that fail stop the project from
// starting; stop hooks that fail are reported, and stopping continues.
type Hooks struct {
	// BeforeStart runs before the services start. Server hooks run after
	// the project is synced; local hooks run before the first sync.
	BeforeStart []Hook `yaml:"before_start,omitempty"`
	// AfterStart runs after the services start.
	AfterStart []Hook `yaml:"after_start,omitempty"`
	// BeforeStop runs while the services are still running.
	BeforeStop []Hook `yaml:"before_stop,omitempty"`
	// AfterStop runs after the services stop and sync ends.
	AfterStop []Hook `yaml:"after_stop,omitempty"`
}

// IsZero reports whether no hooks are declared, so that empty hooks aren't
// written.
func (h Hooks) IsZero() bool {
	return len(h.BeforeStart) == 0 && len(h.AfterStart) == 0 && len(h.BeforeStop) == 0 && len(h.AfterStop) == 0
}

// Hook is a lifecycle command. It's written as a plain string to run on the
// server, in the project folder, or as {local: <command>} to run on this
// computer, in the project folder.
type Hook struct {
	// Run is the shell command.
	Run string
	// Local indicates that the command runs on this computer.
	Local bool
}

// localHook is the mapping form of a local hook.
type localHook struct {
	Local string `yaml:"local"`
}

// UnmarshalYAML implements yaml.Unmarshaler.
func (h *Hook) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		*h = Hook{Run: node.Value}
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: a hook is a command, or {local: <command>} to run it on this computer", node.Line)
	}
	var local localHook
	if err := node.Load(&local, yaml.WithKnownFields()); err != nil {
		return err
	}
	*h = Hook{Run: local.Local, Local: true}
	return nil
}

// MarshalYAML implements yaml.Marshaler.
func (h Hook) MarshalYAML() (any, error) {
	if h.Local {
		return localHook{Local: h.Run}, nil
	}
	return h.Run, nil
}

// Sync configures file synchronization.
type Sync struct {
	// Ignore are extra paths that aren't synced, using sync ignore syntax:
	// a leading slash anchors a path at the project root, and patterns
	// without one match at any depth.
	Ignore []string `yaml:"ignore,omitempty"`
}

// IsZero reports whether no sync settings are declared.
func (s Sync) IsZero() bool {
	return len(s.Ignore) == 0
}

// Service is a service in the manifest. It runs in one of three modes:
//
//   - script: Script, or each of Processes, runs in a container from Image
//     (or Build), with the project mounted, as the owner of the project
//     folder;
//   - image: Image runs as it's defined, optionally with Command;
//   - build: the image built from Build runs, optionally with Command.
type Service struct {
	// Name is the service name. It's the service's key in the manifest.
	Name string `yaml:"-"`
	// Enabled, if false, keeps the service from running.
	Enabled *bool `yaml:"enabled,omitempty"`
	// Image is the container image: the toolchain for a script service, or
	// the image to run.
	Image string `yaml:"image,omitempty"`
	// Build builds the image from a Dockerfile.
	Build *Build `yaml:"build,omitempty"`
	// WorkingDir is where a script service's commands run, relative to the
	// project root.
	WorkingDir string `yaml:"working_dir,omitempty"`
	// Install installs a script service's dependencies before Script. It
	// runs on the first start and when InstallWatch files or the command
	// change.
	Install string `yaml:"install,omitempty"`
	// InstallWatch are files, relative to WorkingDir, whose changes rerun
	// Install.
	InstallWatch []string `yaml:"install_watch,omitempty"`
	// Before are commands a script service runs before Script on every
	// start.
	Before []string `yaml:"before,omitempty"`
	// Script is the command a script service runs.
	Script string `yaml:"script,omitempty"`
	// Environments are the arguments the script takes in each of the
	// manifest's environments (see EnvironmentArgs).
	Environments EnvironmentArgs `yaml:"environments,omitempty"`
	// Processes are commands a script service runs side by side instead of
	// Script, such as each app of a monorepo in one sandbox. Each one's
	// output is labeled with its name, and one that exits is restarted
	// without stopping the others.
	Processes Processes `yaml:"processes,omitempty"`
	// Command overrides an image or build service's default command.
	Command string `yaml:"command,omitempty"`
	// Ports are the ports the service listens on, as "<container>" or
	// "<local>:<container>". They open on localhost on this computer.
	Ports []string `yaml:"ports,omitempty"`
	// Env are environment variables, passed literally.
	Env map[string]string `yaml:"env,omitempty"`
	// EnvFile are env files, relative to the project root, read before Env.
	EnvFile []string `yaml:"env_file,omitempty"`
	// Volumes are named volumes ("data:/var/lib/data") and bind mounts of
	// project folders ("./config:/etc/app:ro").
	Volumes []string `yaml:"volumes,omitempty"`
	// DependsOn are services that must be ready before this one starts.
	DependsOn []string `yaml:"depends_on,omitempty"`
	// Healthcheck tells when the service is ready.
	Healthcheck *Healthcheck `yaml:"healthcheck,omitempty"`
	// Resources limit the CPU and memory the service's container uses.
	Resources *Resources `yaml:"resources,omitempty"`
	// Uses are variables that a script service gets only when another
	// service or process runs too (see Uses).
	Uses Uses `yaml:"uses,omitempty"`
	// Once marks a one-off task that runs to completion.
	Once bool `yaml:"once,omitempty"`
	// User is who a script service runs as: UserOwner (the default) or
	// UserRoot.
	User string `yaml:"user,omitempty"`
}

// Users a script service can run as.
const (
	// UserOwner runs as the owner of the project folder on the server.
	UserOwner = "owner"
	// UserRoot runs as root.
	UserRoot = "root"
)

// Mode is how a service runs.
type Mode string

// Service modes.
const (
	ModeScript Mode = "script"
	ModeImage  Mode = "image"
	ModeBuild  Mode = "build"
)

// Mode returns how the service runs.
func (s *Service) Mode() Mode {
	switch {
	case s.Script != "" || len(s.Processes) > 0:
		return ModeScript
	case s.Build != nil:
		return ModeBuild
	default:
		return ModeImage
	}
}

// IsEnabled reports whether the service runs.
func (s *Service) IsEnabled() bool {
	return s.Enabled == nil || *s.Enabled
}

// Build describes how to build an image. It's written as a context path, or
// as a mapping with the other fields.
type Build struct {
	// Context is the build context, relative to the project root.
	Context string `yaml:"context"`
	// Dockerfile is the Dockerfile, relative to Context.
	Dockerfile string `yaml:"dockerfile,omitempty"`
	// Target is the build stage to build.
	Target string `yaml:"target,omitempty"`
	// Args are build arguments.
	Args map[string]string `yaml:"args,omitempty"`
}

// buildFields is Build without its custom unmarshaling.
type buildFields Build

// UnmarshalYAML implements yaml.Unmarshaler.
func (b *Build) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		*b = Build{Context: node.Value}
		return nil
	}
	return node.Load((*buildFields)(b), yaml.WithKnownFields())
}

// MarshalYAML implements yaml.Marshaler.
func (b Build) MarshalYAML() (any, error) {
	if b.Dockerfile == "" && b.Target == "" && len(b.Args) == 0 {
		return b.Context, nil
	}
	return buildFields(b), nil
}

// Healthcheck tells when a service is ready. It's written as a shell
// command, or as a mapping with the other fields.
type Healthcheck struct {
	// Test is the shell command that succeeds when the service is ready.
	Test string `yaml:"test"`
	// Interval is the time between checks, such as "5s".
	Interval string `yaml:"interval,omitempty"`
	// Timeout is how long a check may take.
	Timeout string `yaml:"timeout,omitempty"`
	// Retries is how many failed checks mark the service unhealthy.
	Retries int `yaml:"retries,omitempty"`
	// StartPeriod is how long failures are ignored after the service starts.
	StartPeriod string `yaml:"start_period,omitempty"`
}

// healthcheckFields is Healthcheck without its custom unmarshaling.
type healthcheckFields Healthcheck

// UnmarshalYAML implements yaml.Unmarshaler.
func (h *Healthcheck) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		*h = Healthcheck{Test: node.Value}
		return nil
	}
	return node.Load((*healthcheckFields)(h), yaml.WithKnownFields())
}

// MarshalYAML implements yaml.Marshaler.
func (h Healthcheck) MarshalYAML() (any, error) {
	if h.Interval == "" && h.Timeout == "" && h.Retries == 0 && h.StartPeriod == "" {
		return h.Test, nil
	}
	return healthcheckFields(h), nil
}

// Resources limit what a service's container uses, so that one service
// can't starve the others, or the server.
type Resources struct {
	// CPUs is how many CPUs the container may use, such as 2 or 0.5.
	CPUs float64 `yaml:"cpus,omitempty"`
	// Memory is the most memory the container may use, such as "4g" or
	// "512m". A container that needs more is stopped and restarted.
	Memory string `yaml:"memory,omitempty"`
}

// Uses are variables that an app gets only when other services or
// processes run on the server too, keyed by their names: for example, the
// URL of an API that runs next to it, instead of the URL of a shared
// instance that its configuration names otherwise. They follow what's
// chosen to run, also when apps are started and stopped one by one.
type Uses map[string]map[string]string

// Environment is an environment that developers can choose.
type Environment struct {
	// Name is the environment's name, such as "test".
	Name string
	// Env are variables that script services and processes get in this
	// environment, after their service's env.
	Env map[string]string
}

// Environments are a manifest's environments, the default first. They're
// written as a list of names, or as a mapping from names to settings
// ({env: {...}}) when some environment has settings.
type Environments []Environment

// NamedEnvironments returns environments without settings.
func NamedEnvironments(names ...string) Environments {
	if len(names) == 0 {
		return nil
	}
	environments := make(Environments, len(names))
	for i, name := range names {
		environments[i] = Environment{Name: name}
	}
	return environments
}

// Names returns the environments' names, in order.
func (e Environments) Names() []string {
	names := make([]string, 0, len(e))
	for _, environment := range e {
		names = append(names, environment.Name)
	}
	return names
}

// Has reports whether an environment is declared.
func (e Environments) Has(name string) bool {
	for _, environment := range e {
		if environment.Name == name {
			return true
		}
	}
	return false
}

// Default returns the default environment's name, or "" if there are none.
func (e Environments) Default() string {
	if len(e) == 0 {
		return ""
	}
	return e[0].Name
}

// environmentSettings is the mapping form of an environment.
type environmentSettings struct {
	Env map[string]string `yaml:"env,omitempty"`
}

// UnmarshalYAML implements yaml.Unmarshaler.
func (e *Environments) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.SequenceNode:
		environments := make(Environments, 0, len(node.Content))
		for _, item := range node.Content {
			if item.Kind != yaml.ScalarNode {
				return fmt.Errorf("line %d: list environments by name, or map each name to its settings, such as \"test: {env: {APP_ENV: test}}\"", item.Line)
			}
			environments = append(environments, Environment{Name: item.Value})
		}
		*e = environments
		return nil
	case yaml.MappingNode:
		environments := make(Environments, 0, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			var settings environmentSettings
			if !(value.Kind == yaml.ScalarNode && value.Tag == "!!null") {
				if value.Kind != yaml.MappingNode {
					return fmt.Errorf("line %d: environment %q must be a mapping of settings, such as \"{env: {APP_ENV: %s}}\"", value.Line, key.Value, key.Value)
				}
				if err := value.Load(&settings, yaml.WithKnownFields()); err != nil {
					return err
				}
			}
			environments = append(environments, Environment{Name: key.Value, Env: settings.Env})
		}
		*e = environments
		return nil
	default:
		return fmt.Errorf("line %d: environments must be a list of names, or a mapping from names to settings", node.Line)
	}
}

// MarshalYAML implements yaml.Marshaler.
func (e Environments) MarshalYAML() (any, error) {
	settings := false
	for _, environment := range e {
		settings = settings || len(environment.Env) > 0
	}
	if !settings {
		return e.Names(), nil
	}
	node := &yaml.Node{Kind: yaml.MappingNode}
	for _, environment := range e {
		value := &yaml.Node{}
		if err := value.Encode(environmentSettings{Env: environment.Env}); err != nil {
			return nil, err
		}
		node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: environment.Name}, value)
	}
	return node, nil
}

// Services are a manifest's services, in declaration order. They're written
// as a mapping from name to service.
type Services []*Service

// Get returns the named service, or nil.
func (s Services) Get(name string) *Service {
	for _, service := range s {
		if service.Name == name {
			return service
		}
	}
	return nil
}

// Enabled returns the services that run, in order.
func (s Services) Enabled() Services {
	var enabled Services
	for _, service := range s {
		if service.IsEnabled() {
			enabled = append(enabled, service)
		}
	}
	return enabled
}

// UnmarshalYAML implements yaml.Unmarshaler.
func (s *Services) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: services must be a mapping from service names to services", node.Line)
	}
	services := make(Services, 0, len(node.Content)/2)
	var errs []error
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		service := &Service{}
		if value.Kind != yaml.MappingNode && !(value.Kind == yaml.ScalarNode && value.Tag == "!!null") {
			errs = append(errs, fmt.Errorf("line %d: service %q must be a mapping of settings", value.Line, key.Value))
		} else if err := value.Load(service, yaml.WithKnownFields()); err != nil {
			errs = append(errs, err)
		}
		service.Name = key.Value
		services = append(services, service)
	}
	*s = services
	return errors.Join(errs...)
}

// MarshalYAML implements yaml.Marshaler.
func (s Services) MarshalYAML() (any, error) {
	node := &yaml.Node{Kind: yaml.MappingNode}
	for _, service := range s {
		value := &yaml.Node{}
		if err := value.Encode(service); err != nil {
			return nil, err
		}
		node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: service.Name}, value)
	}
	return node, nil
}

// Process is an app that a script service runs side by side with others.
type Process struct {
	// Name labels the process's output, and starts and stops it. It's the
	// process's key in the manifest.
	Name string `yaml:"-"`
	// Command is the shell command to run.
	Command string `yaml:"command"`
	// WorkingDir is where the command runs, relative to the project root
	// (by default, its service's working_dir).
	WorkingDir string `yaml:"working_dir,omitempty"`
	// Environments are the arguments the command takes in each of the
	// manifest's environments (see EnvironmentArgs).
	Environments EnvironmentArgs `yaml:"environments,omitempty"`
	// Env are variables for this process only, after its service's and its
	// environment's.
	Env map[string]string `yaml:"env,omitempty"`
	// Ports are the ports this process listens on, written like a
	// service's. They open like the service's own ports, and they tell
	// which ports to open when only some processes run.
	Ports []string `yaml:"ports,omitempty"`
	// Uses are variables the process gets only when other services or
	// processes run too (see Uses).
	Uses Uses `yaml:"uses,omitempty"`
	// Healthcheck tells when the process is ready, for "offload status".
	Healthcheck *Healthcheck `yaml:"healthcheck,omitempty"`
}

// processFields is Process without its custom unmarshaling.
type processFields Process

// IsShort reports whether the process is just a command, so that it's
// written as one.
func (p Process) IsShort() bool {
	return p.WorkingDir == "" && len(p.Environments) == 0 && len(p.Env) == 0 && len(p.Ports) == 0 &&
		len(p.Uses) == 0 && p.Healthcheck == nil
}

// EnvironmentArg is the arguments that a command takes in an environment.
type EnvironmentArg struct {
	// Name is the environment, one of the manifest's environments.
	Name string
	// Args are appended to the command in that environment, such as
	// "--configuration=test" for an Nx target or "--mode=test" for Vite.
	// They may be empty: the command supports the environment as it is.
	Args string
}

// EnvironmentArgs are the environments a command supports, with the
// arguments it takes in each, in the order they're declared. In an
// environment that isn't listed, the command runs as it is (its own
// default), and Offload says so before starting. A command without them
// runs the same in every environment.
type EnvironmentArgs []EnvironmentArg

// Get returns the arguments for an environment.
func (e EnvironmentArgs) Get(name string) (string, bool) {
	for _, arg := range e {
		if arg.Name == name {
			return arg.Args, true
		}
	}
	return "", false
}

// Names returns the environments, in order.
func (e EnvironmentArgs) Names() []string {
	names := make([]string, 0, len(e))
	for _, arg := range e {
		names = append(names, arg.Name)
	}
	return names
}

// UnmarshalYAML implements yaml.Unmarshaler.
func (e *EnvironmentArgs) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: environments must map environments to arguments, such as \"test: --configuration=test\"", node.Line)
	}
	args := make(EnvironmentArgs, 0, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if value.Kind != yaml.ScalarNode {
			return fmt.Errorf("line %d: the arguments for environment %q must be text", value.Line, key.Value)
		}
		args = append(args, EnvironmentArg{Name: key.Value, Args: value.Value})
	}
	*e = args
	return nil
}

// MarshalYAML implements yaml.Marshaler.
func (e EnvironmentArgs) MarshalYAML() (any, error) {
	node := &yaml.Node{Kind: yaml.MappingNode}
	for _, arg := range e {
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: arg.Name},
			&yaml.Node{Kind: yaml.ScalarNode, Value: arg.Args})
	}
	return node, nil
}

// Processes are a service's processes, in the order they're declared.
type Processes []Process

// UnmarshalYAML implements yaml.Unmarshaler.
func (p *Processes) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: processes must be a mapping from names to commands, such as \"web: npm run dev\"", node.Line)
	}
	processes := make(Processes, 0, len(node.Content)/2)
	var errs []error
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		process := Process{Name: key.Value}
		switch value.Kind {
		case yaml.ScalarNode:
			process.Command = value.Value
		case yaml.MappingNode:
			// The long form: a command, and the process's own settings.
			if err := value.Load((*processFields)(&process), yaml.WithKnownFields()); err != nil {
				errs = append(errs, err)
			}
			process.Name = key.Value
		default:
			errs = append(errs, fmt.Errorf("line %d: process %q must be a command, or a mapping with \"command\" and its settings", value.Line, key.Value))
		}
		processes = append(processes, process)
	}
	*p = processes
	return errors.Join(errs...)
}

// MarshalYAML implements yaml.Marshaler.
func (p Processes) MarshalYAML() (any, error) {
	node := &yaml.Node{Kind: yaml.MappingNode}
	for _, process := range p {
		value := &yaml.Node{Kind: yaml.ScalarNode, Value: process.Command}
		if !process.IsShort() {
			value = &yaml.Node{}
			if err := value.Encode(processFields(process)); err != nil {
				return nil, err
			}
		}
		node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: process.Name}, value)
	}
	return node, nil
}

// EnvSet is one of the places in a manifest where variables are set.
type EnvSet struct {
	// Path is the field, such as "services.dev.processes.web.env".
	Path string
	Env  map[string]string
}

// EnvSets returns every place where the manifest sets variables, in the
// file's order, so that checks (such as for secrets) cover all of them.
func (m *Manifest) EnvSets() []EnvSet {
	var sets []EnvSet
	add := func(path string, env map[string]string) {
		if len(env) > 0 {
			sets = append(sets, EnvSet{Path: path, Env: env})
		}
	}
	addUses := func(prefix string, uses Uses) {
		for _, target := range sortedKeys(uses) {
			add(prefix+".uses."+target, uses[target])
		}
	}
	for _, environment := range m.Environments {
		add("environments."+environment.Name+".env", environment.Env)
	}
	for _, service := range m.Services {
		prefix := "services." + service.Name
		add(prefix+".env", service.Env)
		addUses(prefix, service.Uses)
		for _, process := range service.Processes {
			add(prefix+".processes."+process.Name+".env", process.Env)
			addUses(prefix+".processes."+process.Name, process.Uses)
		}
	}
	return sets
}

// sortedKeys returns a map's keys, sorted.
func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// IsManifest reports whether project file content is a manifest rather than
// a session-format project file. Manifests declare a top-level version;
// session-format files never do.
func IsManifest(content []byte) bool {
	var root yaml.Node
	if err := yaml.Load(content, &root); err != nil {
		return false
	}
	mapping := documentContent(&root)
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == "version" {
			return true
		}
	}
	return false
}

// Load reads and validates the manifest at path.
func Load(path string) (*Manifest, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return nil, fmt.Errorf("unable to read %s: %w", DisplayName, err)
	}
	return Parse(data)
}

// Parse parses and validates manifest content. Problems are returned as an
// *Error listing each one with its location.
func Parse(data []byte) (*Manifest, error) {
	if len(data) > maxSize {
		return nil, &Error{Problems: []Problem{{Message: fmt.Sprintf("the file is larger than %d bytes", maxSize)}}}
	}
	var root yaml.Node
	if err := yaml.Load(data, &root); err != nil {
		return nil, &Error{Problems: syntaxProblems(err)}
	}
	document := documentContent(&root)
	if document == nil {
		return nil, &Error{Problems: []Problem{{Message: "the file is empty; it needs at least \"version: 1\""}}}
	}
	if document.Kind != yaml.MappingNode {
		return nil, &Error{Problems: []Problem{{Line: document.Line, Message: "the file must be a mapping of settings, starting with \"version: 1\""}}}
	}

	manifest := &Manifest{}
	if err := document.Load(manifest, yaml.WithKnownFields()); err != nil {
		return nil, &Error{Problems: loadProblems(err)}
	}
	if problems := manifest.validate(); len(problems) > 0 {
		for i := range problems {
			problems[i].Line = lineOf(document, problems[i].segments)
		}
		return nil, &Error{Problems: problems}
	}
	return manifest, nil
}

// Validate checks a manifest built in code (rather than parsed), such as one
// produced by detection. Problems carry paths but no lines.
func (m *Manifest) Validate() error {
	if problems := m.validate(); len(problems) > 0 {
		return &Error{Problems: problems}
	}
	return nil
}

// documentContent returns the top-level node of a parsed document, or nil if
// the document is empty.
func documentContent(root *yaml.Node) *yaml.Node {
	node := root
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return nil
		}
		node = node.Content[0]
	}
	if node.Kind == 0 || node.Kind == yaml.ScalarNode && node.Tag == "!!null" {
		return nil
	}
	return node
}
