// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package autoconfig generates Offload project files (offload.yml) from Docker
// Compose projects. The generated file syncs the project directory to a server
// over SSH, runs the Compose project there, and forwards every published TCP
// port back to the local machine.
package autoconfig

import (
	"errors"
	"fmt"
	"net"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/compose"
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
	".next",
	".nuxt",
	".svelte-kit",
	".turbo",
	".parcel-cache",
	"coverage",
	".DS_Store",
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
	// POSIX form (such as "compose.yaml" or ".offload/compose.yaml").
	ComposeFile string
	// ProjectName is the name used for the remote directory and the Compose
	// project. If empty, it's derived from the project directory name.
	ProjectName string
	// RemoteRoot is the server directory that holds projects. If empty,
	// DefaultRemoteRoot is used.
	RemoteRoot string
	// ExtraIgnores are additional sync ignore patterns.
	ExtraIgnores []string
	// Managed marks the project file as generated from detection, so that
	// "offload up" keeps it up to date until the user takes it over.
	Managed bool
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
	// Managed indicates that the project file is generated from detection
	// and kept up to date by "offload up".
	Managed bool
}

// ManagedMarker marks project files that "offload up" keeps up to date.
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

	plan := &Plan{
		Server:          options.Server,
		ProjectName:     name,
		RemoteDirectory: strings.TrimRight(remoteRoot, "/") + "/" + name,
		ComposeFile:     options.ComposeFile,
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
	plan.Managed = options.Managed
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

// remoteCommand wraps a shell command so that it runs in the project directory
// on the server.
func (p *Plan) remoteCommand(command string) string {
	return fmt.Sprintf(`ssh %s "cd %s && %s"`, p.Server, p.RemoteDirectory, command)
}

// Hooks returns the lifecycle commands for the project file.
func (p *Plan) Hooks() (beforeCreate, afterCreate, beforeTerminate []string) {
	beforeCreate = []string{fmt.Sprintf(`ssh %s "mkdir -p %s"`, p.Server, p.RemoteDirectory)}
	afterCreate = []string{p.remoteCommand(p.composeCommand() + " up -d --build")}
	// Stopping must work even if starting failed before the project reached
	// the server, so a missing Compose file means there's nothing to stop.
	beforeTerminate = []string{fmt.Sprintf(`ssh %s "if [ -f %s/%s ]; then cd %s && %s down; fi"`,
		p.Server, p.RemoteDirectory, p.ComposeFile, p.RemoteDirectory, p.composeCommand())}
	return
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

	if p.Managed {
		line("# Generated by \"offload up\" from the apps it detected in this project.")
		line(ManagedMarker)
		line("# \"offload up\" keeps this file up to date; customize offload.config.yml")
		line("# instead. To edit this file by hand, delete the line above first.")
	} else {
		line("# Generated by \"offload up\" from %s.", p.ComposeFile)
		line("# It's safe to edit: \"offload up\" only creates this file when it's missing.")
	}
	line("#")
	line("# Runs this project on the %q server and forwards its ports to this", p.Server)
	line("# computer, so you can open them at http://localhost:<port>.")
	line("")

	beforeCreate, afterCreate, beforeTerminate := p.Hooks()
	list("beforeCreate", beforeCreate)
	list("afterCreate", afterCreate)
	list("beforeTerminate", beforeTerminate)
	line("")

	line("sync:")
	line("  defaults:")
	line("    ignore:")
	line("      vcs: true")
	line("  %s:", syncSessionName)
	line("    alpha: %s", yamlQuote("."))
	line("    beta: %s", yamlQuote(p.Server+":"+p.RemoteDirectory))
	line("    # Changes flow both ways; if both sides change a file, this computer wins.")
	line("    mode: %s", yamlQuote("two-way-resolved"))
	line("    ignore:")
	line("      paths:")
	for _, ignore := range p.Ignores {
		line("        - %s", yamlQuote(ignore))
	}

	if len(p.Forwards) > 0 {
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

// yamlQuote quotes a string for YAML. Single-quoted scalars only need single
// quotes doubled, which keeps embedded double quotes (as in shell commands)
// readable.
func yamlQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
