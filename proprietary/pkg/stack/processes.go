// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package stack

import (
	"bytes"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

// Services with processes run them under process-compose
// (https://github.com/F1bonacc1/process-compose, Apache-2.0), a supervisor
// built for development environments: it runs processes side by side,
// labels their output, restarts each one on its own, and stops each one's
// whole process group. Offload generates its configuration, and installs a
// pinned, checksum-verified release on the server, next to the project.

const (
	// ProcessesDir holds the generated process-compose configurations, one
	// per service with processes.
	ProcessesDir = Dir + "/processes"
	// ToolsScript installs the tools that services need on the server. It
	// runs on the server before the services start.
	ToolsScript = Dir + "/tools.sh"
	// ToolsDir is where tools are installed on the server. It isn't synced.
	ToolsDir = Dir + "/bin"
)

// Supervisor is the pinned process-compose release.
var Supervisor = Tool{
	Name:    "process-compose",
	Version: "v1.124.0",
	URL:     "https://github.com/F1bonacc1/process-compose/releases/download/{version}/process-compose_linux_{arch}.tar.gz",
	SHA256: map[string]string{
		"amd64": "487ce011d5324b4578d3ec1860aaa1dd3a95bd4b2b433e03791f73a23d215fd3",
		"arm64": "98e02400a05d1da74a6506a4ffb2682b1205b18f02ecfbfdea1005f9389fc52d",
	},
}

// Tool is a binary that's downloaded from a release archive.
type Tool struct {
	// Name is the binary's name, in the archive and once installed.
	Name string
	// Version is the release.
	Version string
	// URL is the archive's address, with {version} and {arch} (amd64 or
	// arm64) placeholders.
	URL string
	// SHA256 are the archives' checksums, by architecture.
	SHA256 map[string]string
}

// processesConfig is the path of a service's process-compose configuration.
func processesConfig(service string) string {
	return path.Join(ProcessesDir, service+".yaml")
}

// processCompose is a process-compose configuration.
type processCompose struct {
	Version string `yaml:"version"`
	// IsStrict rejects unknown fields, so that a mistake here fails loudly.
	IsStrict bool `yaml:"is_strict"`
	// DisableEnvExpansion passes commands through as written, instead of
	// expanding $VARIABLES when the file is read: the shell expands them
	// when the process runs, as it would on a developer's computer.
	DisableEnvExpansion bool                    `yaml:"disable_env_expansion"`
	LogLevel            string                  `yaml:"log_level"`
	Shell               processShell            `yaml:"shell"`
	Processes           map[string]processEntry `yaml:"processes"`
}

type processShell struct {
	Command  string `yaml:"shell_command"`
	Argument string `yaml:"shell_argument"`
}

type processEntry struct {
	Command string `yaml:"command"`
	// WorkingDir is where the command runs, when the process sets it.
	WorkingDir string `yaml:"working_dir,omitempty"`
	// TemplateDisabled passes commands through without Go template
	// rendering, so that braces in them (such as JSON) stay as written.
	TemplateDisabled bool                `yaml:"is_template_disabled"`
	Availability     processAvailability `yaml:"availability"`
	Shutdown         processShutdown     `yaml:"shutdown"`
	ReadinessProbe   *processProbe       `yaml:"readiness_probe,omitempty"`
}

// processProbe is a process-compose probe. A readiness probe only marks the
// process ready; it doesn't restart it.
type processProbe struct {
	Exec                processProbeExec `yaml:"exec"`
	InitialDelaySeconds int              `yaml:"initial_delay_seconds"`
	PeriodSeconds       int              `yaml:"period_seconds"`
	TimeoutSeconds      int              `yaml:"timeout_seconds"`
	FailureThreshold    int              `yaml:"failure_threshold"`
}

type processProbeExec struct {
	Command string `yaml:"command"`
}

type processAvailability struct {
	Restart        string `yaml:"restart"`
	BackoffSeconds int    `yaml:"backoff_seconds"`
}

type processShutdown struct {
	Signal         int `yaml:"signal"`
	TimeoutSeconds int `yaml:"timeout_seconds"`
}

// reapGroup stops whatever a process's command left running when the
// command's shell exits. process-compose starts each process in its own
// process group, but considers it exited only once its output closes, which
// a leftover child (such as a dev server whose watcher crashed) keeps open;
// stopping the group lets the restart happen. Its own TERM is ignored so
// that the shell keeps the command's exit status.
const reapGroup = `trap 'trap "" TERM; kill -TERM 0 2>/dev/null' EXIT` + "\n"

// processCommand is the command that process-compose runs for a process.
func processCommand(command string) string {
	return reapGroup + command
}

// processesFile generates a service's process-compose configuration. Each
// process restarts whenever it exits (a dev server that stops is restarted,
// like a service), and is stopped with SIGTERM, then SIGKILL if it's still
// running after 10 seconds, along with everything it started.
func processesFile(service *manifest.Service) ([]byte, error) {
	config := processCompose{
		Version:             "0.5",
		IsStrict:            true,
		DisableEnvExpansion: true,
		LogLevel:            "info",
		Shell:               processShell{Command: "sh", Argument: "-c"},
		Processes:           make(map[string]processEntry, len(service.Processes)),
	}
	for _, process := range service.Processes {
		entry := processEntry{
			Command:          processCommand(appCommand(process.Env, mergeUses(service.Uses, process.Uses), process.Command, process.Environments)),
			TemplateDisabled: true,
			Availability:     processAvailability{Restart: "always", BackoffSeconds: 2},
			Shutdown:         processShutdown{Signal: 15, TimeoutSeconds: 10},
		}
		if process.WorkingDir != "" {
			entry.WorkingDir = path.Join(workspace, manifest.ProjectPath(process.WorkingDir))
		}
		if check := process.Healthcheck; check != nil {
			retries := defaultHealthRetries
			if check.Retries > 0 {
				retries = check.Retries
			}
			entry.ReadinessProbe = &processProbe{
				Exec:                processProbeExec{Command: check.Test},
				InitialDelaySeconds: seconds(orDefault(check.StartPeriod, defaultHealthStartPeriod)),
				PeriodSeconds:       seconds(orDefault(check.Interval, defaultHealthInterval)),
				TimeoutSeconds:      seconds(orDefault(check.Timeout, defaultHealthTimeout)),
				FailureThreshold:    retries,
			}
		}
		config.Processes[process.Name] = entry
	}
	var out bytes.Buffer
	out.WriteString("# Generated by Offload from offload.yml (services." + service.Name + ".processes).\n")
	out.WriteString("# Recreated on every \"offload up\"; edit offload.yml instead.\n")
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(config); err != nil {
		return nil, fmt.Errorf("unable to generate the processes of %s: %w", service.Name, err)
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// mergeUses returns a process's uses: its service's, and its own, which
// win for the same variable.
func mergeUses(service, process manifest.Uses) manifest.Uses {
	if len(service) == 0 {
		return process
	}
	merged := manifest.Uses{}
	for _, uses := range []manifest.Uses{service, process} {
		for target, env := range uses {
			if merged[target] == nil {
				merged[target] = map[string]string{}
			}
			for key, value := range env {
				merged[target][key] = value
			}
		}
	}
	return merged
}

// seconds returns a valid duration in whole seconds, rounded up, and at
// least 1.
func seconds(value string) int {
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= time.Second {
		return 1
	}
	return int((duration + time.Second - 1) / time.Second)
}

// toolsScript generates the script that installs tools on the server. It
// downloads each one once per server (into the server user's cache), checks
// it against its pinned checksum, and links it into the project's
// .offload/bin, where services' containers see it.
func toolsScript(tools ...Tool) []byte {
	var out strings.Builder
	out.WriteString(`#!/bin/sh
# Generated by Offload: installs the tools that this project's services
# need on the server. Recreated on every "offload up".
set -eu

case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *)
    echo "offload: this server's architecture ($(uname -m)) isn't supported for processes" >&2
    exit 1
    ;;
esac

checksum() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  else
    shasum -a 256 "$1" | cut -d' ' -f1
  fi
}

download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 3 --retry-delay 2 -o "$2" "$1"
  elif command -v wget >/dev/null 2>&1; then
    wget -q -O "$2" "$1"
  else
    echo "offload: curl or wget is needed on the server to download $1" >&2
    return 1
  fi
}

# install name version url sum: installs a tool into .offload/bin.
install_tool() {
  cache="${XDG_CACHE_HOME:-$HOME/.cache}/offload/tools/$1/$2/$arch"
  if [ ! -x "$cache/$1" ]; then
    echo "offload: downloading $1 $2"
    work=$(mktemp -d)
    if ! download "$3" "$work/archive.tar.gz"; then
      rm -rf "$work"
      return 1
    fi
    actual=$(checksum "$work/archive.tar.gz")
    if [ "$actual" != "$4" ]; then
      echo "offload: $3 has checksum $actual, expected $4" >&2
      rm -rf "$work"
      return 1
    fi
    tar -xzf "$work/archive.tar.gz" -C "$work" "$1"
    mkdir -p "$cache"
    chmod 755 "$work/$1"
    mv -f "$work/$1" "$cache/$1.$$"
    mv -f "$cache/$1.$$" "$cache/$1"
    rm -rf "$work"
  fi
  mkdir -p .offload/bin
  if [ ! ".offload/bin/$1" -ef "$cache/$1" ]; then
    ln -f "$cache/$1" ".offload/bin/$1.$$" 2>/dev/null || cp "$cache/$1" ".offload/bin/$1.$$"
    mv -f ".offload/bin/$1.$$" ".offload/bin/$1"
  fi
}
`)
	for _, tool := range tools {
		arches := make([]string, 0, len(tool.SHA256))
		for arch := range tool.SHA256 {
			arches = append(arches, arch)
		}
		sort.Strings(arches)
		out.WriteString("\ncase \"$arch\" in\n")
		for _, arch := range arches {
			url := strings.NewReplacer("{version}", tool.Version, "{arch}", arch).Replace(tool.URL)
			fmt.Fprintf(&out, "  %s) install_tool %s %s %s %s ;;\n", arch, shellQuote(tool.Name), shellQuote(tool.Version), shellQuote(url), shellQuote(tool.SHA256[arch]))
		}
		fmt.Fprintf(&out, "  *) echo \"offload: %s isn't available for $arch\" >&2; exit 1 ;;\nesac\n", tool.Name)
	}
	return []byte(out.String())
}
