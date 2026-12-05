// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/doctor"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/stack"
)

// ---------------------------------------------------------------------------
// Ports moved on this computer.
//
// A port that offload.yml declares opens at the same number on this computer
// and on the server's loopback interface. When another program (often
// another project) already uses it, the developer can open it at another
// number instead. The choice is kept in .offload/local-ports.json, which
// isn't committed or synced: offload.yml belongs to the project's
// developers, and a port that's taken on one computer is free on others.
// ---------------------------------------------------------------------------

// minMovedPort is the lowest port a port can be moved to. Lower ports need
// privileges to listen on in some systems.
const minMovedPort = 1024

// localPorts maps ports that offload.yml declares to the local ports they
// open at on this computer instead.
type localPorts map[uint16]uint16

// localPortsFile is the JSON form of localPorts. Ports are strings in JSON
// object keys.
type localPortsFile struct {
	Ports map[string]uint16 `json:"ports"`
}

// loadLocalPorts reads .offload/local-ports.json. A missing file means no
// moved ports; entries that aren't valid ports are skipped.
func loadLocalPorts(folder *projectFolder) (localPorts, error) {
	data, err := os.ReadFile(folder.path(stack.LocalPortsFile))
	if errors.Is(err, os.ErrNotExist) {
		return localPorts{}, nil
	} else if err != nil {
		return localPorts{}, err
	}
	var stored localPortsFile
	if err := json.Unmarshal(data, &stored); err != nil {
		return localPorts{}, fmt.Errorf("unable to read %s: %w", stack.LocalPortsFile, err)
	}
	ports := localPorts{}
	for key, to := range stored.Ports {
		from, err := strconv.ParseUint(key, 10, 16)
		if err != nil || from == 0 || to < minMovedPort || uint16(from) == to {
			continue
		}
		ports[uint16(from)] = to
	}
	return ports, nil
}

// save writes .offload/local-ports.json, or removes it when no port is
// moved.
func (l localPorts) save(folder *projectFolder) error {
	path := folder.path(stack.LocalPortsFile)
	if len(l) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("unable to remove %s: %w", stack.LocalPortsFile, err)
		}
		return nil
	}
	stored := localPortsFile{Ports: make(map[string]uint16, len(l))}
	for from, to := range l {
		stored.Ports[strconv.Itoa(int(from))] = to
	}
	data, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(folder.path(stack.Dir), 0o755); err != nil {
		return fmt.Errorf("unable to create %s: %w", stack.Dir, err)
	}
	if _, err := os.Stat(folder.path(stack.Gitignore)); errors.Is(err, os.ErrNotExist) {
		if err := writeFileAtomic(folder.path(stack.Gitignore), []byte(stack.GitignoreContent), 0o644); err != nil {
			return err
		}
	}
	return writeFileAtomic(path, append(data, '\n'), 0o644)
}

// declaredPorts returns the local ports that the manifest's enabled
// services declare.
func declaredPorts(m *manifest.Manifest) map[uint16]bool {
	ports := make(map[uint16]bool)
	for _, service := range m.Services.Enabled() {
		for _, port := range service.ParsedPorts() {
			ports[port.Local] = true
		}
	}
	return ports
}

// forManifest returns the moved ports that still apply to the manifest,
// and notes about the ones that don't: ports offload.yml no longer
// declares are dropped silently, and ports moved to one that offload.yml
// now declares (or that another port was moved to) go back.
func (l localPorts) forManifest(m *manifest.Manifest) (localPorts, []string) {
	declared := declaredPorts(m)
	kept := localPorts{}
	var notes []string
	used := make(map[uint16]bool)
	for _, from := range sortedPorts(l) {
		to := l[from]
		if !declared[from] {
			continue
		}
		if declared[to] || used[to] {
			notes = append(notes, fmt.Sprintf("Port %d opens at %d again: %d, which it was moved to on this computer, is now another of the project's ports. "+
				"Move it with \"offload ports move %d\".", from, from, to, from))
			continue
		}
		used[to] = true
		kept[from] = to
	}
	return kept, notes
}

// apply returns a copy of the manifest with the moved ports.
func (l localPorts) apply(m *manifest.Manifest) *manifest.Manifest {
	if len(l) == 0 {
		return m
	}
	moved := *m
	moved.Services = make(manifest.Services, 0, len(m.Services))
	for _, service := range m.Services {
		copied := *service
		copied.Ports = l.rewrite(service.Ports)
		if len(service.Processes) > 0 {
			copied.Processes = make(manifest.Processes, len(service.Processes))
			for i, process := range service.Processes {
				process.Ports = l.rewrite(process.Ports)
				copied.Processes[i] = process
			}
		}
		moved.Services = append(moved.Services, &copied)
	}
	return &moved
}

// rewrite returns port values with the moved local ports.
func (l localPorts) rewrite(values []string) []string {
	if values == nil {
		return nil
	}
	result := make([]string, len(values))
	for i, value := range values {
		result[i] = value
		if port, err := manifest.ParsePort(value); err == nil {
			if to, moved := l[port.Local]; moved {
				result[i] = manifest.Port{Local: to, Container: port.Container}.String()
			}
		}
	}
	return result
}

// declaredFor returns the declared port that opens at local, which is
// local itself unless it was moved there.
func (l localPorts) declaredFor(local uint16) uint16 {
	for from, to := range l {
		if to == local {
			return from
		}
	}
	return local
}

// sortedPorts returns a map's port keys in order.
func sortedPorts[V any](ports map[uint16]V) []uint16 {
	keys := make([]uint16, 0, len(ports))
	for port := range ports {
		keys = append(keys, port)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}

// portOwner returns the service, and process of a sandbox, that declares a
// local port, and the port it listens on in its container.
func portOwner(m *manifest.Manifest, local uint16) (service, process string, container uint16) {
	for _, candidate := range m.Services.Enabled() {
		for _, item := range candidate.Processes {
			for _, port := range item.ParsedPorts() {
				if port.Local == local {
					return candidate.Name, item.Name, port.Container
				}
			}
		}
		for _, value := range candidate.Ports {
			if port, err := manifest.ParsePort(value); err == nil && port.Local == local {
				return candidate.Name, "", port.Container
			}
		}
	}
	return "", "", 0
}

// label names a service, or a sandbox's process, as "dev › web".
func label(service, process string) string {
	if process == "" {
		return service
	}
	return service + " › " + process
}

// ---------------------------------------------------------------------------
// Checking ports before a start.
// ---------------------------------------------------------------------------

// portConflict is a port the project opens that's already taken.
type portConflict struct {
	// Service and Process (of a sandbox) open the port.
	Service string `json:"service"`
	Process string `json:"process,omitempty"`
	// Port is the local port it would open at, and Declared the port in
	// offload.yml (they differ when it was moved on this computer).
	Port     uint16 `json:"port"`
	Declared uint16 `json:"declared"`
	// Container is the port it listens on in its container.
	Container uint16 `json:"container,omitempty"`
	// Local is set when a program on this computer uses the port, and
	// Server when something on the server does.
	Local  bool `json:"local"`
	Server bool `json:"server"`
	// ServerProject is the Compose project on the server that publishes the
	// port, when it's one.
	ServerProject string `json:"serverProject,omitempty"`
	// Suggested is a free port to open it at instead, or 0 if none was
	// found.
	Suggested uint16 `json:"suggested,omitempty"`
}

// portCheck is the result of checking a project's ports.
type portCheck struct {
	Server string `json:"server,omitempty"`
	// ServerChecked is false when the server's ports couldn't be read, so
	// only this computer's were checked.
	ServerChecked bool `json:"serverChecked"`
	// ServerError says why the server's ports couldn't be read.
	ServerError string `json:"serverError,omitempty"`
	// Running is set when the project runs: it holds its own ports, so
	// they aren't checked.
	Running   bool           `json:"running"`
	Conflicts []portConflict `json:"conflicts"`
}

// portProbes tell which ports are taken; tests replace them.
type portProbes struct {
	// localFree reports whether a port can be listened on locally.
	localFree func(uint16) bool
	// server is what uses the server's ports, or nil if unknown.
	server *doctor.ServerPortUse
}

// composeProjectName normalizes a project name the way Docker Compose does,
// to compare it with the label of a container's project.
func composeProjectName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// checkPorts checks that the ports a prepared project opens are free here
// and on the server, and suggests free ports for the ones that aren't.
func checkPorts(p *prepared, moved localPorts, probes portProbes) []portConflict {
	own := composeProjectName(p.name)
	serverTaken := func(port uint16, forConflict bool) (bool, string) {
		if probes.server == nil {
			return false, ""
		}
		project := probes.server.Projects[port]
		if !probes.server.Listening[port] && project == "" {
			return false, ""
		}
		// This project's own containers, left from an earlier run, are
		// replaced when it starts, so they don't count.
		if forConflict && project != "" && composeProjectName(project) == own {
			return false, ""
		}
		return true, project
	}
	reserved := make(map[uint16]bool)
	for _, forward := range p.plan.Forwards {
		reserved[forward.LocalPort] = true
	}
	taken := func(port uint16) bool {
		if port < minMovedPort || reserved[port] {
			return true
		}
		if busy, _ := serverTaken(port, false); busy {
			return true
		}
		return !probes.localFree(port)
	}

	conflicts := []portConflict{}
	for _, forward := range p.plan.Forwards {
		port := forward.LocalPort
		local := !probes.localFree(port)
		server, project := serverTaken(port, true)
		if !local && !server {
			continue
		}
		declared := moved.declaredFor(port)
		service, process, container := portOwner(p.manifest, declared)
		if service == "" {
			service = forward.Service
		}
		conflict := portConflict{Service: service, Process: process, Port: port, Declared: declared, Container: container,
			Local: local, Server: server, ServerProject: project}
		if suggested := freePort(nextPort(port), taken); !taken(suggested) {
			conflict.Suggested = suggested
			reserved[suggested] = true
		}
		conflicts = append(conflicts, conflict)
	}
	return conflicts
}

// liveProbes returns probes of this computer and, unless localOnly, the
// server. A server that can't be reached is reported, not an error.
func liveProbes(server string, localOnly bool) (portProbes, *portCheck) {
	probes := portProbes{localFree: doctor.LocalPortFree}
	check := &portCheck{Server: server, Conflicts: []portConflict{}}
	if localOnly || server == "" {
		return probes, check
	}
	use, err := doctor.ServerPortsInUse(context.Background(), server)
	if err != nil {
		check.ServerError = err.Error()
		return probes, check
	}
	probes.server, check.ServerChecked = use, true
	return probes, check
}

// describeConflict says why a port is taken, as "used by another program on
// this computer and by the project "blog" on devbox".
func describeConflict(conflict portConflict, server string) string {
	var where []string
	if conflict.Local {
		where = append(where, "by another program on this computer")
	}
	if conflict.Server {
		if conflict.ServerProject != "" {
			where = append(where, fmt.Sprintf("by the project %q on %s", conflict.ServerProject, server))
		} else {
			where = append(where, "on "+server)
		}
	}
	return "in use " + strings.Join(where, " and ")
}

// printConflicts lists taken ports with what to do about them.
func printConflicts(out io.Writer, conflicts []portConflict, server string) {
	for _, conflict := range conflicts {
		fmt.Fprintf(out, "  %s localhost:%d (%s) is %s.", errorMark, conflict.Port, label(conflict.Service, conflict.Process), describeConflict(conflict, server))
		if conflict.Suggested != 0 {
			fmt.Fprintf(out, " Port %d is free.", conflict.Suggested)
		}
		fmt.Fprintln(out)
	}
}

// moveSuggested moves each conflicting port to its suggestion, and returns
// how many were moved.
func moveSuggested(moved localPorts, conflicts []portConflict) int {
	count := 0
	for _, conflict := range conflicts {
		if conflict.Suggested == 0 {
			continue
		}
		moved[conflict.Declared] = conflict.Suggested
		count++
	}
	return count
}

// interactive reports whether the developer can answer a question: the
// standard input is a terminal.
func interactive() bool {
	fd := os.Stdin.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}

// confirm asks a yes-or-no question, yes by default.
func confirm(out io.Writer, question string) bool {
	fmt.Fprintf(out, "%s [Y/n] ", question)
	answer, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && answer == "" {
		fmt.Fprintln(out)
		return false
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "", "y", "yes":
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// offload ports
// ---------------------------------------------------------------------------

var portsConfiguration struct {
	json      bool
	localOnly bool
}

// jsonProjectPort is one of a project's ports.
type jsonProjectPort struct {
	Service   string `json:"service"`
	Process   string `json:"process,omitempty"`
	Local     uint16 `json:"local"`
	Container uint16 `json:"container"`
	// Declared is the port in offload.yml, when it was moved on this
	// computer.
	Declared uint16 `json:"declared,omitempty"`
	// Discovered is set for ports found while the project ran, which
	// offload.yml doesn't list.
	Discovered bool `json:"discovered,omitempty"`
}

// openPorts opens the working project with its moved ports.
func openPorts() (*projectFolder, *manifest.Manifest, localPorts, error) {
	folder, m, err := openManifest()
	if err != nil {
		return nil, nil, nil, err
	}
	stored, err := loadLocalPorts(folder)
	if err != nil {
		return nil, nil, nil, err
	}
	moved, _ := stored.forManifest(m)
	return folder, m, moved, nil
}

// projectPorts lists the project's ports on this computer.
func projectPorts(folder *projectFolder, m *manifest.Manifest, moved localPorts) []jsonProjectPort {
	ports := []jsonProjectPort{}
	for _, service := range m.Services.Enabled() {
		add := func(process string, port manifest.Port) {
			entry := jsonProjectPort{Service: service.Name, Process: process, Local: port.Local, Container: port.Container}
			if to, ok := moved[port.Local]; ok {
				entry.Local, entry.Declared = to, port.Local
			}
			ports = append(ports, entry)
		}
		for _, value := range service.Ports {
			if port, err := manifest.ParsePort(value); err == nil {
				add("", port)
			}
		}
		for _, process := range service.Processes {
			for _, port := range process.ParsedPorts() {
				add(process.Name, port)
			}
		}
	}
	discovered := loadDiscoveredPorts(folder)
	for _, service := range sortedKeys(discovered) {
		for _, port := range discovered[service] {
			ports = append(ports, jsonProjectPort{Service: service, Local: port.Local, Container: port.Container, Discovered: true})
		}
	}
	return ports
}

// portsFailure reports an error in the output format that was asked for.
func portsFailure(command *cobra.Command, err error) error {
	if portsConfiguration.json {
		command.SilenceErrors = true
		return jsonFailure(command.OutOrStdout(), err)
	}
	return err
}

func portsMain(command *cobra.Command, _ []string) error {
	folder, m, moved, err := openPorts()
	if err != nil {
		return portsFailure(command, err)
	}
	ports := projectPorts(folder, m, moved)
	out := command.OutOrStdout()
	if portsConfiguration.json {
		return writeJSON(out, ports)
	}
	if len(ports) == 0 {
		fmt.Fprintf(out, "The project doesn't open any ports. List them in %s.\n", manifest.FileName)
		return nil
	}
	for _, port := range ports {
		note := ""
		switch {
		case port.Declared != 0:
			note = fmt.Sprintf("  (moved from %d on this computer)", port.Declared)
		case port.Discovered:
			note = "  (found while it ran)"
		}
		mapped := ""
		if port.Container != port.Local {
			mapped = fmt.Sprintf(" → %d", port.Container)
		}
		fmt.Fprintf(out, "  localhost:%-5d%-8s %s%s\n", port.Local, mapped, label(port.Service, port.Process), note)
	}
	return nil
}

func portsCheckMain(command *cobra.Command, arguments []string) error {
	out := command.OutOrStdout()
	folder, m, moved, err := openPorts()
	if err != nil {
		return portsFailure(command, err)
	}
	server := ""
	if len(arguments) == 1 {
		server = arguments[0]
	} else {
		server = folder.rememberedServer()
	}
	probes, check := liveProbes(server, portsConfiguration.localOnly)
	check.Running = folder.running()
	if !check.Running {
		selection, err := loadSelection(folder)
		if err != nil {
			return portsFailure(command, err)
		}
		target := server
		if target == "" {
			target = "localhost" // only names the server in the plan
		}
		p, err := prepare(folder, m, target, selection)
		if err != nil {
			return portsFailure(command, err)
		}
		check.Conflicts = checkPorts(p, moved, probes)
	}
	if portsConfiguration.json {
		return writeJSON(out, check)
	}
	switch {
	case check.Running:
		fmt.Fprintln(out, "The project is running, so it holds its own ports.")
	case len(check.Conflicts) == 0:
		fmt.Fprintf(out, "%s The project's ports are free.\n", okMark)
	default:
		printConflicts(out, check.Conflicts, server)
		fmt.Fprintln(out, "\nOpen a port at another number on this computer with \"offload ports move <port> [<new-port>]\".")
	}
	if check.ServerError != "" {
		fmt.Fprintf(out, "%s Only this computer's ports were checked: %s\n", warningMark, check.ServerError)
	}
	if len(check.Conflicts) > 0 {
		// Exit with a failure status for scripts; the ports are listed.
		command.SilenceErrors = true
		return errSilent
	}
	return nil
}

// parsePortArgument reads a port given on the command line.
func parsePortArgument(value string) (uint16, error) {
	port, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(value), "localhost:"), 10, 16)
	if err != nil || port == 0 {
		return 0, fmt.Errorf("%q isn't a port: use a number from 1 to 65535", value)
	}
	return uint16(port), nil
}

// findDeclared returns the declared port that a port given on the command
// line names: the port in offload.yml, or the one it was moved to.
func findDeclared(m *manifest.Manifest, moved localPorts, port uint16) (uint16, error) {
	declared := declaredPorts(m)
	if declared[port] {
		return port, nil
	}
	if from := moved.declaredFor(port); from != port {
		return from, nil
	}
	return 0, fmt.Errorf("localhost:%d isn't one of the ports %s lists (see \"offload ports\")", port, manifest.FileName)
}

// jsonMovedPort is the result of offload ports move.
type jsonMovedPort struct {
	Service  string `json:"service"`
	Process  string `json:"process,omitempty"`
	Declared uint16 `json:"declared"`
	Local    uint16 `json:"local"`
	Running  bool   `json:"running"`
}

func portsMoveMain(command *cobra.Command, arguments []string) error {
	out := command.OutOrStdout()
	folder, m, moved, err := openPorts()
	if err != nil {
		return portsFailure(command, err)
	}
	port, err := parsePortArgument(arguments[0])
	if err != nil {
		return portsFailure(command, err)
	}
	from, err := findDeclared(m, moved, port)
	if err != nil {
		return portsFailure(command, err)
	}
	current := from
	if to, ok := moved[from]; ok {
		current = to
	}

	// The project's other ports, as they open now, can't be reused.
	others := make(map[uint16]string)
	for _, entry := range projectPorts(folder, m, moved) {
		if entry.Local != current {
			others[entry.Local] = label(entry.Service, entry.Process)
		}
	}
	var to uint16
	if len(arguments) == 2 {
		if to, err = parsePortArgument(arguments[1]); err != nil {
			return portsFailure(command, err)
		}
	} else {
		to = freePort(nextPort(current), func(candidate uint16) bool {
			return candidate < minMovedPort || others[candidate] != "" || !doctor.LocalPortFree(candidate)
		})
	}

	switch {
	case to == from:
		delete(moved, from)
	case to < minMovedPort:
		return portsFailure(command, fmt.Errorf("use a port from %d to 65535: lower ports need special privileges", minMovedPort))
	case others[to] != "":
		return portsFailure(command, fmt.Errorf("localhost:%d is already %s's port", to, others[to]))
	case to != current && !doctor.LocalPortFree(to):
		return portsFailure(command, fmt.Errorf("localhost:%d is in use on this computer too; choose another port", to))
	default:
		moved[from] = to
	}
	if err := moved.save(folder); err != nil {
		return portsFailure(command, err)
	}

	service, process, _ := portOwner(m, from)
	result := jsonMovedPort{Service: service, Process: process, Declared: from, Local: to, Running: folder.running()}
	if portsConfiguration.json {
		return writeJSON(out, result)
	}
	if to == from {
		fmt.Fprintf(out, "%s %s opens at localhost:%d again, as %s says.\n", okMark, label(service, process), from, manifest.FileName)
	} else {
		fmt.Fprintf(out, "%s %s opens at localhost:%d instead of %d on this computer. %s is unchanged.\n",
			okMark, label(service, process), to, from, manifest.FileName)
	}
	if result.Running {
		fmt.Fprintln(out, "The project is running: the change applies the next time it starts.")
	}
	return nil
}

func portsResetMain(command *cobra.Command, arguments []string) error {
	out := command.OutOrStdout()
	folder, m, moved, err := openPorts()
	if err != nil {
		return portsFailure(command, err)
	}
	var reset []uint16
	if len(arguments) == 0 {
		reset = sortedPorts(moved)
		moved = localPorts{}
	} else {
		for _, argument := range arguments {
			port, err := parsePortArgument(argument)
			if err != nil {
				return portsFailure(command, err)
			}
			from, err := findDeclared(m, moved, port)
			if err != nil {
				return portsFailure(command, err)
			}
			if _, ok := moved[from]; ok {
				delete(moved, from)
				reset = append(reset, from)
			}
		}
	}
	if err := moved.save(folder); err != nil {
		return portsFailure(command, err)
	}
	if portsConfiguration.json {
		if reset == nil {
			reset = []uint16{}
		}
		return writeJSON(out, map[string][]uint16{"reset": reset})
	}
	if len(reset) == 0 {
		fmt.Fprintf(out, "No ports were moved; they open as %s says.\n", manifest.FileName)
		return nil
	}
	for _, port := range reset {
		service, process, _ := portOwner(m, port)
		fmt.Fprintf(out, "%s %s opens at localhost:%d again.\n", okMark, label(service, process), port)
	}
	if folder.running() {
		fmt.Fprintln(out, "The project is running: the change applies the next time it starts.")
	}
	return nil
}

// PortsCommand shows the project's ports, checks them, and moves the ones
// that are taken on this computer.
var PortsCommand = &cobra.Command{
	Use:   "ports",
	Short: "Show the project's ports, and move ones that are taken",
	Long: `Show the ports the project opens on this computer.

A port opens at the same number on this computer and on the server. When
another program or project already uses it, open it at another number with
"offload ports move". The change is kept in .offload/local-ports.json, on
this computer only: offload.yml isn't changed.

Examples:
  offload ports
  offload ports check devbox
  offload ports move 3000          # to the next free port
  offload ports move 3000 3010
  offload ports reset              # back to offload.yml's ports`,
	Args:         cobra.NoArgs,
	RunE:         portsMain,
	SilenceUsage: true,
}

var portsCheckCommand = &cobra.Command{
	Use:          "check [<server>]",
	Short:        "Check that the project's ports are free, and suggest free ones",
	Args:         cobra.MaximumNArgs(1),
	RunE:         portsCheckMain,
	SilenceUsage: true,
}

var portsMoveCommand = &cobra.Command{
	Use:          "move <port> [<new-port>]",
	Short:        "Open a port at another number on this computer (the next free one by default)",
	Args:         cobra.RangeArgs(1, 2),
	RunE:         portsMoveMain,
	SilenceUsage: true,
}

var portsResetCommand = &cobra.Command{
	Use:          "reset [<port>...]",
	Short:        "Open moved ports at offload.yml's numbers again (all by default)",
	RunE:         portsResetMain,
	SilenceUsage: true,
}

func init() {
	PortsCommand.AddCommand(portsCheckCommand, portsMoveCommand, portsResetCommand)
	PortsCommand.PersistentFlags().BoolVar(&portsConfiguration.json, "json", false, "Print machine-readable output")
	portsCheckCommand.Flags().BoolVar(&portsConfiguration.localOnly, "local-only", false, "Check only this computer's ports, not the server's")
}
