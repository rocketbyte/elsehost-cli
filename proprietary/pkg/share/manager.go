// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

// Host runs scripts on a project's host and reaches addresses there (see
// the remote package).
type Host interface {
	// Run runs a POSIX shell script and returns its output.
	Run(ctx context.Context, script string) (string, error)
	// Dial opens a byte stream to an address as the host sees it.
	Dial(ctx context.Context, address string) (io.ReadWriteCloser, error)
}

// Timing of starting a share.
var (
	// startTimeout bounds how long a share may take to get a public URL.
	startTimeout = 45 * time.Second
	// pollInterval is how often a starting connector is checked.
	pollInterval = 750 * time.Millisecond
)

// Result describes a share that Start started or found.
type Result struct {
	// Share is the share.
	Share *Share
	// Existing indicates that the port was already shared.
	Existing bool
}

// Start shares a port with a quick link: it starts the connector, waits until
// it's connected and has a public URL, and returns the share. When that
// doesn't happen in time, it removes the connector and explains why, using
// the connector's log.
func Start(ctx context.Context, host Host, spec *Spec) (*Result, error) {
	script, err := StartScript(spec)
	if err != nil {
		return nil, err
	}
	name, _ := spec.Name()
	output, err := host.Run(ctx, script)
	if err != nil {
		return nil, fmt.Errorf("unable to start sharing: %w", err)
	}
	started := ParseStarted(output)
	if err := started.problem(spec.Service); err != nil {
		return nil, err
	}
	if started.ID == "" {
		return nil, fmt.Errorf("unable to start sharing: unexpected output from the host: %s", lastLines(output, 3))
	}
	share, err := waitForQuickLink(ctx, host, spec, name, started.MetricsAddress)
	if err != nil {
		if started.Existing {
			// A share that was already there isn't ours to remove.
			return nil, err
		}
		return nil, rollBack(ctx, host, spec.Project, name, err)
	}
	return &Result{Share: share, Existing: started.Existing}, nil
}

// problem turns a script's problem into an error about service.
func (s *Started) problem(service string) error {
	switch s.Problem {
	case "":
		return nil
	case ProblemAppStopped:
		return fmt.Errorf("%s isn't running, so there's nothing to share yet: start it (offload start %s), then share it", service, service)
	case ProblemNoNetwork:
		if service == "" {
			return errors.New("none of the project's services run on a container network (they may be stopped, or use \"network_mode: host\"), so nothing can be shared")
		}
		return fmt.Errorf("%s doesn't use a container network (such as with \"network_mode: host\"), so it can't be shared", service)
	case ProblemTunnelInUse:
		return fmt.Errorf("this tunnel already runs somewhere else (%s): a tunnel serves one project; stop it there, or use another tunnel", s.Detail)
	case ProblemOtherTunnel:
		return fmt.Errorf("the project's custom domain already runs another tunnel (%s): stop sharing it first (offload share stop --all)", s.Detail)
	}
	return fmt.Errorf("unable to start sharing: %s", s.Problem)
}

// rollBack removes a connector that didn't start, and explains why with its
// log.
func rollBack(ctx context.Context, host Host, project, name string, cause error) error {
	logs, _ := host.Run(context.WithoutCancel(ctx), LogsScript(name))
	if stop, err := StopScript(project, []string{name}); err == nil {
		host.Run(context.WithoutCancel(ctx), stop)
	}
	PruneProxies(ctx, host, project, nil)
	if reason := connectorReason(logs); reason != "" {
		return fmt.Errorf("%w. The connector said: %s", cause, reason)
	}
	return cause
}

// waitForQuickLink polls a new quick-link connector until it's connected and
// its address is known.
func waitForQuickLink(ctx context.Context, host Host, spec *Spec, name, address string) (*Share, error) {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	client := &Client{Dial: host.Dial, Address: address}
	live := func(url string) *Share {
		return &Share{
			Name: name, Connector: name, Service: spec.Service, Port: spec.Port, LocalPort: spec.LocalPort,
			Mode: ModeQuick, State: StateLive, StartedAt: time.Now().UTC(), MetricsAddress: address, URLs: []string{url},
		}
	}
	var lastErr error
	for attempt := 1; ; attempt++ {
		ready, err := client.Ready(ctx)
		if err == nil && ready {
			var hostname string
			if hostname, err = client.QuickHostname(ctx); err == nil && hostname != "" {
				return live("https://" + hostname), nil
			}
		}
		lastErr = err
		if hint := checkLog(ctx, host, name, attempt); hint != "" {
			return nil, errors.New(hint)
		}
		// Without a way to reach the metrics server (a server that doesn't
		// allow SSH port forwarding), the quick link is read from the log.
		if err != nil {
			if url := quickURLFromList(ctx, host, spec.Project, name); url != "" {
				share := live(url)
				share.MetricsAddress = ""
				return share, nil
			}
		}
		if err := pause(ctx, lastErr); err != nil {
			return nil, err
		}
	}
}

// checkLog reads a connector's log now and then (every sixth attempt) for
// failures that waiting won't fix, and returns advice for one.
func checkLog(ctx context.Context, host Host, name string, attempt int) string {
	if attempt%6 != 0 {
		return ""
	}
	logs, err := host.Run(ctx, LogsScript(name))
	if err != nil {
		return ""
	}
	return permanentFailure(logs)
}

// pause waits before the next attempt, or explains why waiting ended.
func pause(ctx context.Context, lastErr error) error {
	select {
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			if lastErr != nil {
				return fmt.Errorf("the share didn't connect to Cloudflare within %s (%v)", startTimeout, lastErr)
			}
			return fmt.Errorf("the share didn't connect to Cloudflare within %s", startTimeout)
		}
		return ctx.Err()
	case <-time.After(pollInterval):
		return nil
	}
}

// Tunnel describes a project connector that StartTunnel started or found.
type Tunnel struct {
	// Name is the connector's name.
	Name string
	// Existing indicates that the connector already ran the tunnel.
	Existing bool
	// MetricsAddress is the host address of its metrics server.
	MetricsAddress string
}

// StartTunnel starts a project's connector for its custom domain, or finds it
// running the tunnel. It doesn't wait for the connector to connect (see
// WaitForRoutes).
func StartTunnel(ctx context.Context, host Host, spec *TunnelSpec) (*Tunnel, error) {
	script, err := StartTunnelScript(spec)
	if err != nil {
		return nil, err
	}
	name, _ := TunnelContainerName(spec.Project)
	output, err := host.Run(ctx, script)
	if err != nil {
		return nil, fmt.Errorf("unable to start the project's tunnel: %w", err)
	}
	started := ParseStarted(output)
	if err := started.problem(""); err != nil {
		return nil, err
	}
	if started.ID == "" {
		return nil, fmt.Errorf("unable to start the project's tunnel: unexpected output from the host: %s", lastLines(output, 3))
	}
	return &Tunnel{Name: name, Existing: started.Existing, MetricsAddress: started.MetricsAddress}, nil
}

// WaitForRoutes waits until a project connector is connected and its
// configuration has arrived, and, when want isn't nil, until want accepts its
// routes. It returns the routes.
func WaitForRoutes(ctx context.Context, host Host, tunnel *Tunnel, want func([]Route) bool) ([]Route, error) {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	client := &Client{Dial: host.Dial, Address: tunnel.MetricsAddress}
	var lastErr error
	var lastRoutes []Route
	for attempt := 1; ; attempt++ {
		ready, err := client.Ready(ctx)
		if err == nil && ready {
			var routes []Route
			if routes, err = client.Routes(ctx); err == nil && len(routes) > 0 {
				lastRoutes = routes
				if want == nil || want(routes) {
					return routes, nil
				}
			}
		}
		lastErr = err
		if hint := checkLog(ctx, host, tunnel.Name, attempt); hint != "" {
			return nil, errors.New(hint)
		}
		if err := pause(ctx, lastErr); err != nil {
			if lastRoutes != nil {
				return lastRoutes, errRoutesPending
			}
			return nil, err
		}
	}
}

// errRoutesPending means the connector runs, but not (yet) with the routes
// that were expected.
var errRoutesPending = errors.New("the tunnel's routes didn't arrive in time")

// TunnelTokenResult is what sharing with a tunnel token found.
type TunnelTokenResult struct {
	// Shares are the routes that reach the requested origins.
	Shares []*Share
	// Missing are the requested origins without a route.
	Missing []string
	// Existing indicates that the connector already ran.
	Existing bool
	// Routes are all of the tunnel's routes.
	Routes []Route
}

// StartWithTunnelToken runs the project's connector with the developer's
// tunnel and returns the shares that its routes (set in the dashboard) give
// the requested origins. When none of them has a route, a connector started
// for this is removed.
func StartWithTunnelToken(ctx context.Context, host Host, spec *TunnelSpec, origins []string) (*TunnelTokenResult, error) {
	tunnel, err := StartTunnel(ctx, host, spec)
	if err != nil {
		return nil, err
	}
	routes, err := WaitForRoutes(ctx, host, tunnel, nil)
	if err != nil && !errors.Is(err, errRoutesPending) {
		if tunnel.Existing {
			return nil, err
		}
		return nil, rollBack(ctx, host, spec.Project, tunnel.Name, err)
	}
	result := &TunnelTokenResult{Existing: tunnel.Existing, Routes: routes}
	connector := &Share{
		Name: tunnel.Name, Connector: tunnel.Name, Mode: ModeDomain, TunnelID: spec.Token.TunnelID,
		State: StateLive, StartedAt: time.Now().UTC(), MetricsAddress: tunnel.MetricsAddress, containerState: "running",
	}
	// The shared apps were checked to run before the connector started.
	all := routeShares(connector, routes, func(string) bool { return true }, nil)
	for _, origin := range origins {
		found := false
		for _, share := range all {
			if share.Hostname != "" && Origin(share.Service, share.Port) == strings.ToLower(origin) {
				result.Shares = append(result.Shares, share)
				found = true
			}
		}
		if !found {
			result.Missing = append(result.Missing, origin)
		}
	}
	if len(result.Shares) == 0 && len(origins) > 0 {
		cause := noRouteError(origins, routes)
		if tunnel.Existing {
			return nil, cause
		}
		if stop, err := StopScript(spec.Project, []string{tunnel.Name}); err == nil {
			host.Run(context.WithoutCancel(ctx), stop)
		}
		return nil, cause
	}
	return result, nil
}

// noRouteError explains what to set in the Cloudflare dashboard for a tunnel
// whose routes don't reach the origins.
func noRouteError(origins []string, routes []Route) error {
	var current []string
	for _, route := range routes {
		current = append(current, route.Hostname+" → "+route.Service)
	}
	has := "it has none yet"
	if len(current) > 0 {
		has = "it has: " + strings.Join(current, ", ")
	}
	return fmt.Errorf("none of this tunnel's public hostnames point at %s (%s). In the Cloudflare dashboard, "+
		"open the tunnel's Published application routes (Public hostnames), and add one whose service is %s",
		strings.Join(origins, ", "), has, strings.Join(origins, " or "))
}

// quickURLFromList reads a quick link from its connector's log.
func quickURLFromList(ctx context.Context, host Host, project, name string) string {
	script, err := ListScript(project)
	if err != nil {
		return ""
	}
	output, err := host.Run(ctx, script)
	if err != nil {
		return ""
	}
	for _, share := range ParseList(output) {
		if share.Name == name && share.State == StateLive && len(share.URLs) > 0 {
			return share.URLs[0]
		}
	}
	return ""
}

// List returns a project's shares: its quick links, and the public hostnames
// of its tunnel, read from its connector. A connector whose metrics server
// can't be reached is still listed, with the reason.
func List(ctx context.Context, host Host, project string) ([]*Share, error) {
	shares, _, err := list(ctx, host, project)
	return shares, err
}

// list is List, which also returns what ListScript reported.
func list(ctx context.Context, host Host, project string) ([]*Share, *listing, error) {
	script, err := ListScript(project)
	if err != nil {
		return nil, nil, err
	}
	output, err := host.Run(ctx, script)
	if err != nil {
		return nil, nil, err
	}
	listed := parseListing(output)
	var shares []*Share
	for _, share := range listed.shares {
		if share.Mode != ModeDomain {
			shares = append(shares, share)
			continue
		}
		if share.containerState != "running" {
			share.URLs = []string{}
			shares = append(shares, share)
			continue
		}
		routes, err := (&Client{Dial: host.Dial, Address: share.MetricsAddress}).Routes(ctx)
		if err != nil {
			share.URLs = []string{}
			share.State, share.Detail = StateError, "Couldn't read the tunnel's hostnames: "+err.Error()
			shares = append(shares, share)
			continue
		}
		shares = append(shares, routeShares(share, routes, func(service string) bool { return listed.running[service] }, listed.proxies)...)
	}
	sort.SliceStable(shares, func(i, j int) bool {
		if shares[i].LocalPort != shares[j].LocalPort {
			return shares[i].LocalPort < shares[j].LocalPort
		}
		return shares[i].Name < shares[j].Name
	})
	return shares, listed, nil
}

// Stop removes connectors of a project by name (quick links, or the
// project's connector with all its hostnames), and their tokens, then the
// proxies no share uses any more.
func Stop(ctx context.Context, host Host, project string, connectors []string) error {
	if len(connectors) == 0 {
		return nil
	}
	script, err := StopScript(project, connectors)
	if err != nil {
		return err
	}
	if _, err := host.Run(ctx, script); err != nil {
		return fmt.Errorf("unable to stop sharing: %w", err)
	}
	PruneProxies(ctx, host, project, nil)
	return nil
}

// ShareMetrics is a share's metrics, or why they're unavailable.
type ShareMetrics struct {
	// Name is the connector's name (see Share.Connector).
	Name string `json:"name"`
	// Metrics are the connector's metrics, if they could be read.
	Metrics *Metrics `json:"metrics,omitempty"`
	// Error is why they couldn't.
	Error string `json:"error,omitempty"`
}

// CollectMetrics reads the metrics of the connectors that serve shares, once
// per connector.
func CollectMetrics(ctx context.Context, host Host, shares []*Share) []ShareMetrics {
	var connectors []*Share
	seen := map[string]bool{}
	for _, share := range shares {
		if !seen[share.Connector] {
			seen[share.Connector] = true
			connectors = append(connectors, share)
		}
	}
	results := make([]ShareMetrics, len(connectors))
	done := make(chan struct{})
	for i, share := range connectors {
		go func() {
			defer func() { done <- struct{}{} }()
			results[i].Name = share.Connector
			if share.containerState != "" && share.containerState != "running" {
				results[i].Error = "the connector isn't running"
				return
			}
			metrics, err := (&Client{Dial: host.Dial, Address: share.MetricsAddress}).Metrics(ctx)
			if err != nil {
				results[i].Error = err.Error()
				return
			}
			results[i].Metrics = metrics
		}()
	}
	for range connectors {
		<-done
	}
	return results
}

// permanentFailures map what a connector logs on failures that retrying
// won't fix to what the developer should do.
var permanentFailures = []struct{ log, hint string }{
	{"Failed to get tunnel", "Cloudflare doesn't know this tunnel: it may have been deleted, or its token replaced. Copy the token again from the Cloudflare dashboard"},
	{"Unauthorized", "Cloudflare refused the tunnel token: copy it again from the Cloudflare dashboard"},
	{"tunnel token is not valid", "Cloudflare refused the tunnel token: copy it again from the Cloudflare dashboard"},
	{"failed to unmarshal quick Tunnel", "Cloudflare couldn't create a quick link right now (they're rate limited); try again in a minute, or share on your own domain"},
	{"429 Too Many Requests", "Cloudflare couldn't create a quick link right now (they're rate limited); try again in a minute, or share on your own domain"},
}

// permanentFailure returns advice for a connector log that shows a failure
// that retrying won't fix, or "".
func permanentFailure(logs string) string {
	for _, failure := range permanentFailures {
		if strings.Contains(logs, failure.log) {
			return failure.hint
		}
	}
	return ""
}

// connectorReason picks the lines of a connector's log that explain a
// failure: its errors, or else its last lines.
func connectorReason(logs string) string {
	var errorLines []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, " ERR ") || strings.Contains(line, "error=") {
			errorLines = append(errorLines, strings.TrimSpace(line))
		}
	}
	if len(errorLines) > 0 {
		if len(errorLines) > 3 {
			errorLines = errorLines[len(errorLines)-3:]
		}
		return strings.Join(errorLines, " | ")
	}
	return lastLines(logs, 3)
}

// lastLines returns the last non-empty lines of text, joined.
func lastLines(text string, count int) string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	if len(lines) > count {
		lines = lines[len(lines)-count:]
	}
	return strings.Join(lines, " | ")
}
