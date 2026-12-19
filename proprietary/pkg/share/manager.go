// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"context"
	"errors"
	"fmt"
	"io"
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

// Start shares a port: it starts the connector, waits until it's connected
// and has a public URL, and returns the share. When that doesn't happen in
// time, it removes the connector (and its token) and explains why, using the
// connector's log.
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
	switch started.Problem {
	case "":
	case ProblemAppStopped:
		return nil, fmt.Errorf("%s isn't running, so there's nothing to share yet: start it (offload start %s), then share it", spec.Service, spec.Service)
	case ProblemNoNetwork:
		return nil, fmt.Errorf("%s doesn't use a container network (such as with \"network_mode: host\"), so it can't be shared", spec.Service)
	case ProblemTunnelInUse:
		return nil, fmt.Errorf("this tunnel already shares another app (%s): stop that share first, or use another tunnel", started.Detail)
	default:
		return nil, fmt.Errorf("unable to start sharing: %s", started.Problem)
	}
	if started.ID == "" {
		return nil, fmt.Errorf("unable to start sharing: unexpected output from the host: %s", lastLines(output, 3))
	}

	share, err := waitUntilLive(ctx, host, spec, name, started.MetricsAddress)
	if err != nil {
		if started.Existing {
			// A share that was already there isn't ours to remove.
			return nil, err
		}
		logs, _ := host.Run(context.WithoutCancel(ctx), LogsScript(name))
		if stop, stopErr := StopScript(spec.Project, []string{name}); stopErr == nil {
			host.Run(context.WithoutCancel(ctx), stop)
		}
		if reason := connectorReason(logs); reason != "" {
			return nil, fmt.Errorf("%w. The connector said: %s", err, reason)
		}
		return nil, err
	}
	return &Result{Share: share, Existing: started.Existing}, nil
}

// waitUntilLive polls a new connector until it's connected and its public
// URLs are known.
func waitUntilLive(ctx context.Context, host Host, spec *Spec, name, address string) (*Share, error) {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	client := &Client{Dial: host.Dial, Address: address}
	var lastErr error
	var routes []Route
	for attempt := 1; ; attempt++ {
		hostnames, done, err := probe(ctx, client, spec, &routes)
		if err != nil && done {
			return nil, err
		}
		lastErr = err
		if done {
			share := &Share{
				Name: name, Service: spec.Service, Port: spec.Port, LocalPort: spec.LocalPort,
				Mode: spec.Mode, State: StateLive, StartedAt: time.Now().UTC(), MetricsAddress: address,
			}
			if spec.Token != nil {
				share.TunnelID = spec.Token.TunnelID
			}
			share.SetHostnames(hostnames)
			return share, nil
		}
		// Some failures (such as a deleted tunnel) won't fix themselves, so
		// the log is checked now and then instead of waiting them out.
		if attempt%6 == 0 {
			if logs, err := host.Run(ctx, LogsScript(name)); err == nil {
				if hint := permanentFailure(logs); hint != "" {
					return nil, errors.New(hint)
				}
			}
		}
		// Without a way to reach the metrics server (a server that doesn't
		// allow SSH port forwarding), a quick link is read from the log.
		if err != nil && spec.Mode == ModeQuick {
			if url := quickURLFromList(ctx, host, spec.Project, name); url != "" {
				share := &Share{
					Name: name, Service: spec.Service, Port: spec.Port, LocalPort: spec.LocalPort,
					Mode: spec.Mode, State: StateLive, StartedAt: time.Now().UTC(), URLs: []string{url},
				}
				return share, nil
			}
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				if spec.Mode == ModeDomain && len(routes) > 0 {
					return nil, noRouteError(spec, routes)
				}
				if lastErr != nil {
					return nil, fmt.Errorf("the share didn't connect to Cloudflare within %s (%v)", startTimeout, lastErr)
				}
				return nil, fmt.Errorf("the share didn't connect to Cloudflare within %s", startTimeout)
			}
			return nil, ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

// probe checks a starting connector once. It returns the share's hostnames
// and done once they're known; an error with done means it can't work.
func probe(ctx context.Context, client *Client, spec *Spec, routes *[]Route) ([]string, bool, error) {
	ready, err := client.Ready(ctx)
	if err != nil {
		return nil, false, err
	}
	if !ready {
		return nil, false, nil
	}
	if spec.Mode == ModeQuick {
		hostname, err := client.QuickHostname(ctx)
		if err != nil || hostname == "" {
			return nil, false, err
		}
		return []string{hostname}, true, nil
	}
	found, err := client.Routes(ctx)
	if err != nil {
		return nil, false, err
	}
	// The configuration arrives shortly after the first connection.
	if len(found) == 0 {
		return nil, false, nil
	}
	*routes = found
	if hostnames := HostnamesFor(found, spec.Origin()); len(hostnames) > 0 {
		return hostnames, true, nil
	}
	return nil, true, noRouteError(spec, found)
}

// noRouteError explains what to set in the Cloudflare dashboard for a
// tunnel whose routes don't reach the shared app.
func noRouteError(spec *Spec, routes []Route) error {
	var current []string
	for _, route := range routes {
		current = append(current, route.Hostname+" → "+route.Service)
	}
	return fmt.Errorf("none of this tunnel's public hostnames point at %s (it has: %s). In the Cloudflare dashboard, "+
		"open the tunnel's Published application routes (Public hostnames), and set a hostname's service to %s",
		spec.Service, strings.Join(current, ", "), spec.Origin())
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

// List returns a project's shares, with the public hostnames of domain
// shares from their connectors. Shares whose metrics server can't be
// reached are still listed, with the reason.
func List(ctx context.Context, host Host, project string) ([]*Share, error) {
	script, err := ListScript(project)
	if err != nil {
		return nil, err
	}
	output, err := host.Run(ctx, script)
	if err != nil {
		return nil, err
	}
	shares := ParseList(output)
	for _, share := range shares {
		if share.Mode != ModeDomain || share.containerState != "running" {
			continue
		}
		client := &Client{Dial: host.Dial, Address: share.MetricsAddress}
		routes, err := client.Routes(ctx)
		if err != nil {
			share.SetHostnames(nil)
			share.Detail = "Couldn't read the tunnel's hostnames: " + err.Error()
			continue
		}
		origin := (&Spec{Service: share.Service, Port: share.Port}).Origin()
		share.SetHostnames(HostnamesFor(routes, origin))
		if len(routes) > 0 && len(share.URLs) == 0 {
			share.State, share.Detail = StateError, noRouteError(&Spec{Service: share.Service, Port: share.Port}, routes).Error()
		}
	}
	return shares, nil
}

// Stop removes shares of a project by name.
func Stop(ctx context.Context, host Host, project string, names []string) error {
	if len(names) == 0 {
		return nil
	}
	script, err := StopScript(project, names)
	if err != nil {
		return err
	}
	if _, err := host.Run(ctx, script); err != nil {
		return fmt.Errorf("unable to stop sharing: %w", err)
	}
	return nil
}

// ShareMetrics is a share's metrics, or why they're unavailable.
type ShareMetrics struct {
	// Name is the share's name.
	Name string `json:"name"`
	// Metrics are the connector's metrics, if they could be read.
	Metrics *Metrics `json:"metrics,omitempty"`
	// Error is why they couldn't.
	Error string `json:"error,omitempty"`
}

// CollectMetrics reads the metrics of shares.
func CollectMetrics(ctx context.Context, host Host, shares []*Share) []ShareMetrics {
	results := make([]ShareMetrics, len(shares))
	done := make(chan struct{})
	for i, share := range shares {
		go func() {
			defer func() { done <- struct{}{} }()
			results[i].Name = share.Name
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
	for range shares {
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
