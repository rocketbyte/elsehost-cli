// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package stack

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/share"
)

// Removing a project deletes everything it created on the server: its
// containers, networks, and volumes, the images built for it, its folder
// (synced files, dependencies, and caches), and its registry logins. Docker
// Compose labels everything it creates with the project's name, so what
// the project created is found by that label, even when its Compose file
// is gone or changed. Images that were pulled (such as postgres:17) carry no
// label and are shared with other projects, so they stay, as do the tools
// that Offload caches once per server.

// removeLabel is the label that Docker Compose sets on what it creates.
const removeLabel = "com.docker.compose.project"

// removeBusybox removes files that the server's user can't, such as ones a
// service that runs as root created in the project folder.
const removeBusybox = "busybox:1.37"

// Removal is what removing a project deletes on the server.
type Removal struct {
	// ProjectName is the Compose project name.
	ProjectName string
	// Directory is the project folder on the server, such as
	// "~/offload/shop". It must be the project's own folder in the
	// default remote root.
	Directory string
	// ComposeFile is the project's Compose file, relative to Directory.
	ComposeFile string
}

// removablePath matches Compose files that are safe in a shell word.
var removablePath = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// check refuses removals that could delete anything but the project's own
// folder.
func (r Removal) check(defaultRoot string) error {
	if !projectNamePattern.MatchString(r.ProjectName) {
		return fmt.Errorf("invalid project name %q", r.ProjectName)
	}
	if r.Directory != defaultRoot+"/"+r.ProjectName {
		return fmt.Errorf("the project's server folder %q isn't Elsehost's folder for %s, so it isn't removed", r.Directory, r.ProjectName)
	}
	if r.ComposeFile != "" && (!removablePath.MatchString(r.ComposeFile) || strings.HasPrefix(r.ComposeFile, "/") ||
		strings.HasPrefix(r.ComposeFile, "-") || strings.Contains(path.Clean(r.ComposeFile), "..")) {
		return fmt.Errorf("unsupported Compose file %q", r.ComposeFile)
	}
	return nil
}

// directory returns the folder for a shell, with "~/" as $HOME.
func (r Removal) directory() string {
	if rest, ok := strings.CutPrefix(r.Directory, "~/"); ok {
		return `"$HOME"/` + shellQuote(rest)
	}
	return shellQuote(r.Directory)
}

// ListScript returns a script that lists, without changing anything, what
// removing the project deletes: lines "<kind> <name>", where kind is
// container, volume, network, image, folder, or logins.
func (r Removal) ListScript(defaultRoot string) (string, error) {
	if err := r.check(defaultRoot); err != nil {
		return "", err
	}
	label := shellQuote("label=" + removeLabel + "=" + r.ProjectName)
	var script strings.Builder
	script.WriteString("set -u\n")
	fmt.Fprintf(&script, "docker ps -a --filter %s --format 'container {{.Names}}' 2>/dev/null || true\n", label)
	fmt.Fprintf(&script, "docker ps -a %s --format 'container {{.Names}}' 2>/dev/null || true\n", r.sharesFilter())
	fmt.Fprintf(&script, "docker volume ls --filter %s --format 'volume {{.Name}}' 2>/dev/null || true\n", label)
	fmt.Fprintf(&script, "docker network ls --filter %s --format 'network {{.Name}}' 2>/dev/null || true\n", label)
	fmt.Fprintf(&script, "docker image ls --filter %s --format 'image {{.Repository}}:{{.Tag}}' 2>/dev/null | sort -u || true\n", label)
	fmt.Fprintf(&script, "if [ -d %[1]s ]; then echo \"folder %[2]s ($(du -sh %[1]s 2>/dev/null | cut -f1))\"; fi\n", r.directory(), r.Directory)
	fmt.Fprintf(&script, "if [ -d \"$HOME\"/%[1]s ]; then echo 'logins ~/%[1]s'; fi\n", shellQuote(RegistryCredentialsDir(r.ProjectName)))
	return script.String(), nil
}

// RemoveScript returns a script that deletes what ListScript lists. Each
// step continues when there's nothing to delete, and the script fails if
// something can't be deleted, after trying the rest.
func (r Removal) RemoveScript(defaultRoot string) (string, error) {
	if err := r.check(defaultRoot); err != nil {
		return "", err
	}
	label := shellQuote("label=" + removeLabel + "=" + r.ProjectName)
	directory := r.directory()
	var script strings.Builder
	script.WriteString("set -u\nfailed=0\n")
	// Compose stops the services in order first, when it still can.
	if r.ComposeFile != "" {
		fmt.Fprintf(&script, "if [ -f %[1]s/%[2]s ]; then (cd %[1]s && docker compose -f %[2]s down --volumes --remove-orphans --timeout 10 >/dev/null 2>&1) || true; fi\n",
			directory, shellQuote(r.ComposeFile))
	}
	// Volumes without a name have no label either: only the containers and
	// the list in the folder tell them, so they go first.
	fmt.Fprintf(&script, "(%s) || failed=1\n", StopContainersScript(r.ProjectName, r.Directory))
	// Then whatever carries the project's label.
	for _, step := range []struct{ list, remove string }{
		{"docker ps -aq " + r.sharesFilter(), "docker rm -f"},
		{"docker ps -aq --filter " + label, "docker rm -f -v"},
		{"docker volume ls -q --filter " + label, "docker volume rm -f"},
		{"docker network ls -q --filter " + label, "docker network rm"},
		{"docker image ls -q --filter " + label + " | sort -u", "docker rmi -f"},
	} {
		fmt.Fprintf(&script, "ids=$(%s 2>/dev/null) || ids=\n", step.list)
		fmt.Fprintf(&script, "if [ -n \"$ids\" ]; then %s $ids >/dev/null || failed=1; fi\n", step.remove)
	}
	// The folder holds files created in containers; ones the server's
	// user can't remove are removed from a container.
	fmt.Fprintf(&script, `if [ -e %[1]s ]; then
  rm -rf -- %[1]s 2>/dev/null || {
    docker run --rm -v %[1]s:/target %[2]s sh -c 'rm -rf /target/* /target/.[!.]* /target/..?*' >/dev/null 2>&1
    rm -rf -- %[1]s
  } || failed=1
fi
`, directory, removeBusybox)
	fmt.Fprintf(&script, "rm -rf -- \"$HOME\"/%s || failed=1\n", shellQuote(RegistryCredentialsDir(r.ProjectName)))
	script.WriteString("exit $failed\n")
	return script.String(), nil
}

// sharesFilter returns docker filter flags that select the project's share
// connectors (see package share), which run outside its Compose project.
func (r Removal) sharesFilter() string {
	return "--filter label=" + share.LabelShare + " --filter " + shellQuote("label="+share.LabelProject+"="+r.ProjectName)
}
