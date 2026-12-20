// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	projectcmd "github.com/rocketbyte/offload-runtime/cmd/offload/project"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/doctor"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/listen"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/remote"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/stack"
)

// Port discovery: after a project starts, Offload checks which ports its
// services actually listen on. A service that listens on a port offload.yml
// doesn't declare (because the port was a guess, or the app chose another
// one) gets that port opened on this computer too, at the same number when
// it's free, and the port is remembered in .elsehost/ports.json so that it
// opens from the start next time. offload.yml isn't changed: it's the
// developers' file, and Offload says what to add to it.

// Timings of port discovery; tests shorten them.
var (
	// discoveryTimeout is how long to wait for services to listen on their
	// declared ports, since dev servers can take a while to start.
	discoveryTimeout = 90 * time.Second
	// discoveryQuiet is how long to watch services that don't declare ports,
	// once the others are ready.
	discoveryQuiet = 15 * time.Second
	// discoveryInterval is the time between checks.
	discoveryInterval = 2 * time.Second
)

// discoveredPorts are ports found by port discovery, by service.
type discoveredPorts map[string][]manifest.Port

// loadDiscoveredPorts reads .elsehost/ports.json. A missing or unreadable
// file means nothing was discovered.
func loadDiscoveredPorts(folder *projectFolder) discoveredPorts {
	data, err := os.ReadFile(folder.path(stack.DiscoveredPortsFile))
	if err != nil {
		return discoveredPorts{}
	}
	var stored map[string][]string
	if json.Unmarshal(data, &stored) != nil {
		return discoveredPorts{}
	}
	ports := discoveredPorts{}
	for service, values := range stored {
		for _, value := range values {
			if port, err := manifest.ParsePort(value); err == nil {
				ports[service] = append(ports[service], port)
			}
		}
	}
	return ports
}

// save writes .elsehost/ports.json, or removes it when nothing is discovered.
func (d discoveredPorts) save(folder *projectFolder) error {
	path := folder.path(stack.DiscoveredPortsFile)
	if len(d) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("unable to remove %s: %w", stack.DiscoveredPortsFile, err)
		}
		return nil
	}
	stored := make(map[string][]string, len(d))
	for service, ports := range d {
		for _, port := range ports {
			stored[service] = append(stored[service], port.String())
		}
	}
	data, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(folder.path(stack.Dir), 0o755); err != nil {
		return fmt.Errorf("unable to create %s: %w", stack.Dir, err)
	}
	return writeFileAtomic(path, append(data, '\n'), 0o644)
}

// discoverable reports whether port discovery applies to a service: scripts
// and built images. Ready-made images (such as databases) are reachable only
// by the project's services unless offload.yml gives them ports, and one-off
// tasks don't serve anything.
func discoverable(service *manifest.Service) bool {
	return service.IsEnabled() && !service.Once && service.Mode() != manifest.ModeImage
}

// reconcile drops discovered ports that no longer apply: services that were
// removed or turned off, and container ports that offload.yml now declares.
// When inUse is set, local ports that are in use (by another program, or a
// port offload.yml now uses) are moved to free ones.
func (d discoveredPorts) reconcile(m *manifest.Manifest, inUse func(uint16) bool) discoveredPorts {
	taken := make(map[uint16]bool)
	for _, service := range m.Services.Enabled() {
		for _, port := range service.ParsedPorts() {
			taken[port.Local] = true
		}
	}
	result := discoveredPorts{}
	for _, name := range sortedKeys(d) {
		service := m.Services.Get(name)
		if service == nil || !discoverable(service) {
			continue
		}
		declared := make(map[uint16]bool)
		for _, port := range service.ParsedPorts() {
			declared[port.Container] = true
		}
		for _, port := range d[name] {
			if declared[port.Container] {
				continue
			}
			if taken[port.Local] || (inUse != nil && inUse(port.Local)) {
				port.Local = freePort(port.Local, func(candidate uint16) bool {
					return taken[candidate] || (inUse != nil && inUse(candidate))
				})
			}
			taken[port.Local] = true
			result[name] = append(result[name], port)
		}
	}
	return result
}

// apply returns a copy of the manifest with the discovered ports added to
// their services.
func (d discoveredPorts) apply(m *manifest.Manifest) *manifest.Manifest {
	if len(d) == 0 {
		return m
	}
	effective := *m
	effective.Services = make(manifest.Services, 0, len(m.Services))
	for _, service := range m.Services {
		if ports := d[service.Name]; len(ports) > 0 {
			copied := *service
			copied.Ports = slices.Clone(service.Ports)
			for _, port := range ports {
				copied.Ports = append(copied.Ports, port.String())
			}
			service = &copied
		}
		effective.Services = append(effective.Services, service)
	}
	return &effective
}

// freePort returns the first port from start that isn't taken, staying in
// the unprivileged range.
func freePort(start uint16, taken func(uint16) bool) uint16 {
	port := start
	for range 1000 {
		if !taken(port) {
			return port
		}
		port = nextPort(port)
	}
	return start
}

// localPortInUse reports whether a local port can't be listened on.
func localPortInUse(port uint16) bool {
	return !doctor.LocalPortFree(port)
}

// serviceState tracks a service during port discovery.
type serviceState struct {
	service *manifest.Service
	// declared are the container ports that are already opened.
	declared []uint16
	// previous is the last check's undeclared ports, so that only ports that
	// stay open are opened.
	previous string
	done     bool
	// partial indicates that only some of a sandbox's processes run, so
	// some of its ports are expected to be closed.
	partial bool
}

// discovery is the result of port discovery.
type discovery struct {
	// opened are the ports that were opened, by service.
	opened discoveredPorts
	// listening are the ports that services with opened ports listen on.
	listening map[string][]uint16
	// warnings explain services that can't be reached.
	warnings []string
}

// discoverPorts checks which ports a started project's services listen on,
// and opens the ones that offload.yml doesn't declare. Problems are reported
// as warnings: the project is already running.
func discoverPorts(out io.Writer, folder *projectFolder, p *prepared, server string) {
	result := watchPorts(context.Background(), p, server, listen.Probe)
	for _, warning := range result.warnings {
		fmt.Fprintf(out, "  %s %s\n", warningMark, warning)
	}
	if len(result.opened) == 0 {
		return
	}
	if err := openDiscoveredPorts(out, folder, p, server, result); err != nil {
		fmt.Fprintf(out, "  %s Couldn't open the ports that were found: %v\n", warningMark, err)
	}
}

// probeFunc reads services' listeners; it's listen.Probe outside tests.
type probeFunc func(ctx context.Context, server, directory, composeFile string, services []string) (map[string][]listen.Listener, error)

// watchPorts watches the services' listeners until every service that
// declares ports listens on them, or until discoveryTimeout, and returns the
// undeclared ports that services listen on.
func watchPorts(ctx context.Context, p *prepared, server string, probe probeFunc) *discovery {
	result := &discovery{opened: discoveredPorts{}, listening: map[string][]uint16{}}
	if p.effective.Compose != "" {
		return result
	}
	var states []*serviceState
	var names []string
	for _, service := range p.effective.Services {
		// Services that aren't chosen to run don't listen on anything.
		if !discoverable(service) || (p.resolved != nil && !slices.Contains(p.resolved.Start, service.Name)) {
			continue
		}
		state := &serviceState{service: service}
		if p.resolved != nil {
			_, state.partial = p.resolved.Processes[service.Name]
		}
		for _, port := range service.ParsedPorts() {
			state.declared = append(state.declared, port.Container)
		}
		states = append(states, state)
		names = append(names, service.Name)
	}
	if len(states) == 0 {
		return result
	}

	start := time.Now()
	var latest map[string][]listen.Listener
	for {
		checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		listeners, err := probe(checkCtx, server, p.plan.RemoteDirectory, p.files.ComposeFile, names)
		cancel()
		if err != nil {
			result.warnings = append(result.warnings, fmt.Sprintf("Couldn't check which ports the services listen on: %v", err))
			return result
		}
		latest = listeners

		waiting, watching := false, false
		for _, state := range states {
			if state.done {
				continue
			}
			open, loopback := splitListeners(listeners[state.service.Name])
			if len(state.declared) > 0 && containsAll(open, state.declared) {
				state.done = true
				continue
			}
			for _, port := range state.declared {
				if slices.Contains(loopback, port) {
					result.warnings = append(result.warnings, loopbackWarning(state.service.Name, port))
					state.done = true
				}
			}
			if state.done {
				continue
			}
			// Act once the open ports have stayed the same for two checks, so
			// that a port that a dev server opens briefly while starting isn't
			// opened.
			undeclared := without(open, state.declared)
			signature := fmt.Sprint(open)
			if len(open) > 0 && signature == state.previous {
				if len(undeclared) > 0 {
					for _, port := range undeclared {
						result.opened[state.service.Name] = append(result.opened[state.service.Name], manifest.Port{Local: port, Container: port})
					}
					result.listening[state.service.Name] = open
				} else if !state.partial {
					// It listens only on known ports, but not on all of them:
					// a declared port isn't used.
					result.warnings = append(result.warnings, fmt.Sprintf(
						"%s listens on port %s, but not on %s. If it doesn't use %s, remove it from its ports in %s.",
						state.service.Name, joinPorts(open), joinPorts(without(state.declared, open)),
						pluralIt(len(without(state.declared, open))), manifest.DisplayName))
				}
				state.done = true
				continue
			}
			state.previous = signature
			if len(state.declared) > 0 {
				waiting = true
			} else {
				watching = true
			}
		}

		elapsed := time.Since(start)
		if !waiting && (!watching || elapsed >= discoveryQuiet) {
			break
		}
		if elapsed >= discoveryTimeout {
			break
		}
		select {
		case <-ctx.Done():
			return result
		case <-time.After(discoveryInterval):
		}
	}

	// Services that still don't listen on their declared ports might be
	// slow to start, or broken.
	for _, state := range states {
		if state.done || len(state.declared) == 0 {
			continue
		}
		open, _ := splitListeners(latest[state.service.Name])
		missing := without(state.declared, open)
		if state.partial && len(open) > 0 {
			continue // the closed ports may belong to processes that don't run
		}
		var also string
		if len(open) > 0 {
			also = fmt.Sprintf(", only on %s", joinPorts(open))
		}
		result.warnings = append(result.warnings, fmt.Sprintf(
			"%s doesn't listen on port %s yet%s. It may still be starting; if not, check its logs, or the port in %s.",
			state.service.Name, joinPorts(missing), also, manifest.DisplayName))
	}
	return result
}

// openDiscoveredPorts publishes the discovered ports, forwards them to this
// computer, and remembers them.
func openDiscoveredPorts(out io.Writer, folder *projectFolder, p *prepared, server string, found *discovery) error {
	opened := found.opened
	// Pick local ports that are free here and on the server, starting from
	// the port the service listens on.
	serverPorts, _ := doctor.ServerPorts(context.Background(), server)
	taken := make(map[uint16]bool)
	for _, forward := range p.plan.Forwards {
		taken[forward.LocalPort] = true
	}
	inUse := func(port uint16) bool {
		return taken[port] || serverPorts[port] || localPortInUse(port)
	}
	remembered := loadDiscoveredPorts(folder)
	services := sortedKeys(opened)
	for _, name := range services {
		for _, port := range opened[name] {
			port.Local = freePort(port.Container, inUse)
			taken[port.Local] = true
			remembered[name] = append(remembered[name], port)
		}
	}
	if err := remembered.save(folder); err != nil {
		return err
	}

	// Regenerate the project's files with the ports, get them to the server,
	// and recreate the services to publish the ports.
	selection, _ := loadSelection(folder)
	updated, err := prepare(folder, p.manifest, server, selection)
	if err != nil {
		return err
	}
	if err := updated.write(folder); err != nil {
		return err
	}
	sessionFile := folder.sessionFile()
	if err := projectcmd.Flush(sessionFile); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// The selection's variables keep the environment and the chosen
	// processes of the services that are recreated.
	variables := strings.Join(updated.resolved.Variables(services...), " ")
	recreate := fmt.Sprintf("cd %s && %s docker compose -f %s up -d --no-deps %s\n",
		updated.plan.RemoteDirectory, variables, updated.files.ComposeFile, strings.Join(services, " "))
	if _, err := remote.Run(ctx, server, recreate); err != nil {
		return fmt.Errorf("unable to publish the ports: %w", err)
	}

	// The ports opened now, as they were assigned local ports.
	type openedPort struct {
		service string
		port    manifest.Port
	}
	var newPorts []openedPort
	for _, name := range services {
		for _, port := range updated.discovered[name] {
			if slices.ContainsFunc(opened[name], func(candidate manifest.Port) bool { return candidate.Container == port.Container }) {
				newPorts = append(newPorts, openedPort{name, port})
			}
		}
	}
	for _, opened := range newPorts {
		for _, forward := range updated.plan.Forwards {
			// On this computer, Docker publishes the port on localhost.
			if forward.Service != opened.service || forward.LocalPort != opened.port.Local || updated.plan.Local() {
				continue
			}
			if err := projectcmd.AddForward(sessionFile, forward.Name, forward.Source(), forward.Destination(server)); err != nil {
				return err
			}
		}
		fmt.Fprintf(out, "  %s %s listens on port %d, which %s doesn't list; opened it at http://localhost:%d\n",
			okMark, opened.service, opened.port.Container, manifest.DisplayName, opened.port.Local)
		fmt.Fprintf(out, "      To keep it there, add it to %s: ports: [%s]\n", manifest.DisplayName,
			suggestedPorts(p.manifest.Services.Get(opened.service), opened.port, found.listening[opened.service]))
	}
	return nil
}

// suggestedPorts is the ports line to put in offload.yml for a service to
// keep a discovered port: the declared ports that the service listens on,
// and the discovered one. Declared ports that nothing listens on are left
// out.
func suggestedPorts(service *manifest.Service, discovered manifest.Port, listening []uint16) string {
	var values []string
	for _, value := range service.Ports {
		if port, err := manifest.ParsePort(value); err == nil && slices.Contains(listening, port.Container) {
			values = append(values, fmt.Sprintf("%q", value))
		}
	}
	values = append(values, fmt.Sprintf("%q", discovered.String()))
	return strings.Join(values, ", ")
}

// loopbackWarning explains a service that listens only inside its container.
func loopbackWarning(service string, port uint16) string {
	return fmt.Sprintf("%s listens on port %d only inside its container (on localhost), so it can't be reached. "+
		"Make it listen on all interfaces: for example set HOST: 0.0.0.0 in its env, or pass --host 0.0.0.0.", service, port)
}

// splitListeners returns the ports that are reachable from outside the
// container and the ones that listen only on its loopback interface.
func splitListeners(listeners []listen.Listener) (open, loopback []uint16) {
	for _, listener := range listeners {
		if listener.Loopback {
			loopback = append(loopback, listener.Port)
		} else {
			open = append(open, listener.Port)
		}
	}
	return open, loopback
}

// containsAll reports whether ports contains every port in wanted.
func containsAll(ports, wanted []uint16) bool {
	for _, port := range wanted {
		if !slices.Contains(ports, port) {
			return false
		}
	}
	return true
}

// without returns the ports that aren't in excluded, sorted.
func without(ports, excluded []uint16) []uint16 {
	var result []uint16
	for _, port := range ports {
		if !slices.Contains(excluded, port) {
			result = append(result, port)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result
}

// joinPorts formats ports as "3000", "3000 or 3001", or "3000, 3001, or 3002".
func joinPorts(ports []uint16) string {
	texts := make([]string, len(ports))
	for i, port := range ports {
		texts[i] = fmt.Sprint(port)
	}
	switch len(texts) {
	case 0:
		return ""
	case 1:
		return texts[0]
	case 2:
		return texts[0] + " or " + texts[1]
	}
	return strings.Join(texts[:len(texts)-1], ", ") + ", or " + texts[len(texts)-1]
}

// pluralIt returns "it" or "them".
func pluralIt(count int) string {
	if count == 1 {
		return "it"
	}
	return "them"
}
