// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package offloadcli implements the "offload up", "offload down", and
// "offload doctor" commands, which automate running a Docker Compose project
// on a server: generating the project file, checking the server, and driving
// the project lifecycle.
package offloadcli

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/fatih/color"

	"github.com/rocketbyte/elsehost-cli/pkg/project"
	"github.com/rocketbyte/elsehost-cli/pkg/url"
	"github.com/rocketbyte/elsehost-cli/pkg/url/forwarding"

	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/autoconfig"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/doctor"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/remote"
)

// projectSummary is what the commands need to know about a project file.
type projectSummary struct {
	// folder is the project's folder on an SSH server.
	folder string
	// server is the SSH destination that the project syncs to.
	server string
	// forwards are the project's port forwards, sorted by local port.
	forwards []forwardSummary
}

// forwardSummary describes one port forward.
type forwardSummary struct {
	// name is the forwarding session name.
	name string
	// localPort is the local listening port.
	localPort uint16
	// remotePort is the destination port on the server.
	remotePort uint16
}

// localPorts returns the local listening ports.
func (s *projectSummary) localPorts() []uint16 {
	var ports []uint16
	for _, forward := range s.forwards {
		ports = append(ports, forward.localPort)
	}
	return ports
}

// remotePorts returns the server destination ports.
func (s *projectSummary) remotePorts() []uint16 {
	var ports []uint16
	for _, forward := range s.forwards {
		if forward.remotePort != 0 {
			ports = append(ports, forward.remotePort)
		}
	}
	return ports
}

// summarizePlan describes a freshly generated plan.
func summarizePlan(plan *autoconfig.Plan) *projectSummary {
	summary := &projectSummary{server: plan.Server}
	for _, forward := range plan.Forwards {
		summary.forwards = append(summary.forwards, forwardSummary{
			name:       forward.Name,
			localPort:  forward.LocalPort,
			remotePort: forward.RemotePort,
		})
	}
	return summary
}

// summarizeProjectFile describes an existing project file. The server is taken
// from the first SSH synchronization endpoint (sessions sorted by name), or is
// this computer when a session syncs into Offload's local folder of
// projects.
func summarizeProjectFile(path string) (*projectSummary, error) {
	configuration, err := project.LoadConfiguration(path)
	if err != nil {
		return nil, fmt.Errorf("unable to load %s: %w", filepath.Base(path), err)
	}

	summary := &projectSummary{}
	var names []string
	for name := range configuration.Synchronization {
		if name != "defaults" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		session := configuration.Synchronization[name]
		for _, endpoint := range []string{session.Beta, session.Alpha} {
			parsed, err := url.Parse(endpoint, url.Kind_Synchronization, endpoint == session.Alpha)
			if err == nil && parsed.Protocol == url.Protocol_SSH {
				summary.server, summary.folder = sshDestination(parsed), parsed.Path
				break
			}
		}
		// A project that runs on this computer syncs into a local folder:
		// its beta is a local path, unlike the project folder (alpha).
		if summary.server == "" && session.Beta != session.Alpha && isLocalCopy(session.Beta) {
			summary.server = remote.Local
		}
		if summary.server != "" {
			break
		}
	}
	if summary.server == "" {
		return nil, fmt.Errorf("%s doesn't sync to an SSH server or this computer, so there's no server to run on", filepath.Base(path))
	}

	for name, forward := range configuration.Forwarding {
		if name == "defaults" {
			continue
		}
		summary.forwards = append(summary.forwards, forwardSummary{
			name:       name,
			localPort:  forwardingPort(forward.Source, true),
			remotePort: forwardingPort(forward.Destination, false),
		})
	}
	sort.Slice(summary.forwards, func(i, j int) bool {
		return summary.forwards[i].localPort < summary.forwards[j].localPort
	})
	return summary, nil
}

// isLocalCopy indicates whether a sync endpoint is a project folder in
// Offload's folder of projects on this computer (~/offload/<name>), which is
// where projects that run on this computer are synced to.
func isLocalCopy(endpoint string) bool {
	parsed, err := url.Parse(endpoint, url.Kind_Synchronization, false)
	if err != nil || parsed.Protocol != url.Protocol_Local {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	root := filepath.Join(home, strings.TrimPrefix(autoconfig.DefaultRemoteRoot, "~/"))
	return filepath.Dir(filepath.Clean(parsed.Path)) == root
}

// sshDestination converts an SSH URL into an argument for the ssh command.
func sshDestination(u *url.URL) string {
	destination := u.Host
	if u.User != "" {
		destination = u.User + "@" + destination
	}
	if u.Port != 0 {
		return "ssh://" + destination + ":" + strconv.Itoa(int(u.Port))
	}
	return destination
}

// forwardingPort extracts the TCP port from a forwarding URL, returning zero
// if the URL isn't a TCP endpoint.
func forwardingPort(raw string, first bool) uint16 {
	parsed, err := url.Parse(raw, url.Kind_Forwarding, first)
	if err != nil {
		return 0
	}
	protocol, address, err := forwarding.Parse(parsed.Path)
	if err != nil || !strings.HasPrefix(protocol, "tcp") {
		return 0
	}
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return 0
	}
	value, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return 0
	}
	return uint16(value)
}

// fileExists indicates whether or not a regular file exists at path.
func fileExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if err == nil {
		return info.Mode().IsRegular(), nil
	} else if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

var (
	// okMark, warningMark, and errorMark prefix check results.
	okMark      = color.GreenString("✓")
	warningMark = color.YellowString("!")
	errorMark   = color.RedString("✗")
)

// printReport writes check results.
func printReport(out io.Writer, report *doctor.Report) {
	for _, result := range report.Results {
		mark := okMark
		switch result.Status {
		case doctor.StatusWarning:
			mark = warningMark
		case doctor.StatusError:
			mark = errorMark
		}
		fmt.Fprintf(out, "  %s %s: %s\n", mark, result.Name, result.Detail)
		if result.Fix != "" {
			fmt.Fprintf(out, "      Fix: %s\n", result.Fix)
		}
	}
}

// printWarnings writes plan warnings.
func printWarnings(out io.Writer, warnings []string) {
	for _, warning := range warnings {
		fmt.Fprintf(out, "  %s %s\n", warningMark, warning)
	}
}

// serverName names a server for people: "this computer" for the local
// server, or its SSH destination.
func serverName(server string) string {
	if remote.IsLocal(server) {
		return "this computer"
	}
	return server
}

// quotedServer names a server for people, quoting SSH destinations.
func quotedServer(server string) string {
	if remote.IsLocal(server) {
		return "this computer"
	}
	return strconv.Quote(server)
}
