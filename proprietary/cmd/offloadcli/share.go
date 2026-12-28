// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/rocketbyte/elsehost-cli/pkg/mutagen"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/cloudflare"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/remote"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/share"
)

// ---------------------------------------------------------------------------
// offload share: make a running app reachable on the internet.
// ---------------------------------------------------------------------------

// shareConfiguration stores the share commands' flags.
var shareConfiguration struct {
	json          bool
	tokenFile     string
	tokenStdin    bool
	apiTokenFile  string
	apiTokenStdin bool
	keepHost      bool
	all           bool
	domain        string
	hostname      string
}

// remoteHost runs share scripts on a server through the remote package.
type remoteHost struct {
	server string
}

// Run implements share.Host.
func (h remoteHost) Run(ctx context.Context, script string) (string, error) {
	result, err := remote.Run(ctx, h.server, script)
	if err != nil {
		return "", err
	}
	return result.Output, nil
}

// Dial implements share.Host.
func (h remoteHost) Dial(ctx context.Context, address string) (io.ReadWriteCloser, error) {
	return remote.Dial(ctx, h.server, address)
}

// queryHost is remoteHost for commands that only read: they share a connection.
type queryHost struct {
	server string
}

// Run implements share.Host.
func (h queryHost) Run(ctx context.Context, script string) (string, error) {
	result, err := remote.Query(ctx, h.server, script)
	if err != nil {
		return "", err
	}
	return result.Output, nil
}

// Dial implements share.Host.
func (h queryHost) Dial(ctx context.Context, address string) (io.ReadWriteCloser, error) {
	return remote.QueryDial(ctx, h.server, address)
}

// shareTarget is a port that can be shared.
type shareTarget struct {
	// label names what listens on the port: an app or a service.
	label string
	// service and port are the Compose service and container port.
	service string
	port    uint16
	// published is the port the service publishes on the host.
	published uint16
	// localPort is the port forwarded to this computer.
	localPort uint16
}

// describe names a target for people.
func (t shareTarget) describe() string {
	return fmt.Sprintf("%s (localhost:%d)", t.label, t.localPort)
}

// shareTargets returns the ports of a running project that can be shared:
// the ports it forwards to this computer, with the container ports they
// reach.
func shareTargets(p *prepared) []shareTarget {
	var targets []shareTarget
	for _, forward := range p.plan.Forwards {
		label, shown := p.forwardLabel(forward)
		if !shown {
			continue
		}
		var port uint16
		for _, service := range p.compose.Services {
			if service.Name != forward.Service {
				continue
			}
			for _, mapping := range service.Ports {
				if mapping.Published == forward.RemotePort && mapping.Protocol == "tcp" {
					port = mapping.Target
				}
			}
		}
		if port == 0 {
			continue
		}
		targets = append(targets, shareTarget{label: label, service: forward.Service, port: port, published: forward.RemotePort, localPort: forward.LocalPort})
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].localPort < targets[j].localPort })
	return targets
}

// resolveTarget finds the target a developer named: a forwarded local port
// ("3000"), an app or service ("web"), or a service and container port
// ("web:5173").
func resolveTarget(targets []shareTarget, text string) (shareTarget, error) {
	var matches []shareTarget
	if port, err := strconv.ParseUint(text, 10, 16); err == nil {
		for _, target := range targets {
			if target.localPort == uint16(port) {
				matches = append(matches, target)
			}
		}
	} else {
		name, portText, withPort := strings.Cut(text, ":")
		for _, target := range targets {
			if target.service != name && target.label != name {
				continue
			}
			if withPort && strconv.Itoa(int(target.port)) != portText {
				continue
			}
			matches = append(matches, target)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	var choices []string
	for _, target := range targets {
		choices = append(choices, fmt.Sprintf("%d (%s)", target.localPort, target.label))
	}
	if len(targets) == 0 {
		return shareTarget{}, errors.New("this project doesn't forward any ports, so there's nothing to share")
	}
	if len(matches) > 1 {
		return shareTarget{}, fmt.Errorf("%q has several ports; name one of them: %s", text, strings.Join(choices, ", "))
	}
	return shareTarget{}, fmt.Errorf("there's no forwarded port %q; the project forwards %s", text, strings.Join(choices, ", "))
}

// readSecret reads a secret from a file or standard input. Secrets are never
// accepted as arguments or environment variables, which other processes can
// see.
func readSecret(in io.Reader, file string, stdin bool, what, flags string) (string, bool, error) {
	var data []byte
	var err error
	switch {
	case file != "" && stdin:
		return "", false, fmt.Errorf("use either %s", flags)
	case file != "":
		data, err = os.ReadFile(file)
	case stdin:
		data, err = io.ReadAll(io.LimitReader(in, 64*1024))
	default:
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("unable to read the %s: %w", what, err)
	}
	return string(data), true, nil
}

// readToken reads a tunnel token, if one was given.
func readToken(in io.Reader) (*share.Token, error) {
	text, given, err := readSecret(in, shareConfiguration.tokenFile, shareConfiguration.tokenStdin, "tunnel token", "--token-file or --token-stdin")
	if err != nil || !given {
		return nil, err
	}
	return share.ParseToken(text)
}

// readAPI reads a Cloudflare API token, if one was given, and returns a
// client for it.
func readAPI(in io.Reader) (*cloudflare.Client, error) {
	if shareConfiguration.apiTokenStdin && shareConfiguration.tokenStdin {
		return nil, errors.New("only one token can be read from standard input")
	}
	text, given, err := readSecret(in, shareConfiguration.apiTokenFile, shareConfiguration.apiTokenStdin, "Cloudflare API token", "--api-token-file or --api-token-stdin")
	if err != nil || !given {
		return nil, err
	}
	return cloudflare.New(text, cloudflare.WithUserAgent("offload/"+mutagen.Version))
}

// hostIdentity returns who and where the host is, which names the project's
// tunnel on it.
func hostIdentity(ctx context.Context, host share.Host) (string, error) {
	output, err := host.Run(ctx, share.HostIdentityScript)
	identity := strings.TrimSpace(output)
	if err != nil || identity == "" || strings.Contains(identity, "\n") {
		return "", fmt.Errorf("unable to identify the host: %v", err)
	}
	return identity, nil
}

// defaultLabels returns the hostname label of each target on a custom
// domain: its app and the project ("web-shop"), and its published port too
// when an app has several ("api-8000-shop"). Elsehost shows the same names.
func defaultLabels(targets []shareTarget, project string) map[shareTarget]string {
	count := map[string]int{}
	for _, target := range targets {
		count[target.label]++
	}
	labels := map[shareTarget]string{}
	for _, target := range targets {
		name := target.label
		if count[target.label] > 1 {
			name += "-" + strconv.Itoa(int(target.published))
		}
		labels[target] = share.Label(name + "-" + project)
	}
	return labels
}

// jsonShare is a share in JSON output.
type jsonShare struct {
	*share.Share
	// Label names what listens on the port.
	Label string `json:"label,omitempty"`
	// Existing indicates that the port was already shared.
	Existing bool `json:"existing,omitempty"`
}

// jsonShares is the output of "offload share list --json".
type jsonShares struct {
	Server string      `json:"server"`
	Shares []jsonShare `json:"shares"`
	// Ports are the ports that can be shared.
	Ports []jsonSharePort `json:"ports"`
}

// jsonSharePort is a port that can be shared.
type jsonSharePort struct {
	Label     string `json:"label"`
	Service   string `json:"service"`
	Port      uint16 `json:"port"`
	LocalPort uint16 `json:"localPort"`
	// HostLabel is its default hostname on a custom domain, under the
	// domain: <app>-<project>.
	HostLabel string `json:"hostLabel"`
}

// jsonShareProblem is a port that wasn't shared.
type jsonShareProblem struct {
	Label     string `json:"label"`
	LocalPort uint16 `json:"localPort"`
	Hostname  string `json:"hostname,omitempty"`
	Error     string `json:"error"`
}

// jsonShareAll is the output of "offload share --all --json".
type jsonShareAll struct {
	Shares   []jsonShare        `json:"shares"`
	Problems []jsonShareProblem `json:"problems"`
}

// jsonShareStop is the output of "offload share stop --json".
type jsonShareStop struct {
	Stopped  []string `json:"stopped"`
	Warnings []string `json:"warnings,omitempty"`
}

// jsonShareMetrics is the output of "offload share metrics --json".
type jsonShareMetrics struct {
	Metrics []share.ShareMetrics `json:"metrics"`
}

// jsonDomain is a domain in "offload share domains --json".
type jsonDomain struct {
	Name    string             `json:"name"`
	Account cloudflare.Account `json:"account"`
	// Tunnels indicates that the token can manage the account's tunnels.
	Tunnels bool   `json:"tunnels"`
	Problem string `json:"problem,omitempty"`
}

// jsonDomains is the output of "offload share domains --json".
type jsonDomains struct {
	Domains []jsonDomain `json:"domains"`
}

// shareFailure reports an error, as JSON with --json.
func shareFailure(command *cobra.Command, err error) error {
	if shareConfiguration.json {
		command.SilenceErrors = true
		return jsonFailure(command.OutOrStdout(), err)
	}
	return err
}

// labelOf names what listens on a shared port.
func labelOf(targets []shareTarget, s *share.Share) string {
	for _, target := range targets {
		if target.service == s.Service && target.port == s.Port {
			return target.label
		}
	}
	if s.Service == "" {
		return "custom domain"
	}
	return s.Service
}

// shareOutcome is what sharing a target did.
type shareOutcome struct {
	target   shareTarget
	share    *share.Share
	existing bool
	err      error
	hostname string
}

// shareMode is how a share command shares.
type shareMode int

const (
	modeQuick shareMode = iota
	modeAccount
	modeTunnelToken
)

func shareMain(command *cobra.Command, arguments []string) error {
	all := shareConfiguration.all
	if len(arguments) == 0 && !all {
		return shareListMain(command, arguments)
	}
	if len(arguments) > 0 && all {
		return shareFailure(command, errors.New("name a port, or use --all, not both"))
	}
	token, err := readToken(command.InOrStdin())
	if err != nil {
		return shareFailure(command, err)
	}
	api, err := readAPI(command.InOrStdin())
	if err != nil {
		return shareFailure(command, err)
	}
	mode := modeQuick
	switch {
	case token != nil && (api != nil || shareConfiguration.domain != ""):
		return shareFailure(command, errors.New("share with either a tunnel token or a Cloudflare account (--domain), not both"))
	case token != nil:
		mode = modeTunnelToken
	case shareConfiguration.domain != "" && api == nil:
		return shareFailure(command, errors.New("sharing on a domain needs a Cloudflare API token (--api-token-file or --api-token-stdin)"))
	case api != nil && shareConfiguration.domain == "":
		return shareFailure(command, errors.New("name the domain to share on with --domain (see \"eh share domains\")"))
	case api != nil:
		mode = modeAccount
	}
	if shareConfiguration.hostname != "" && (mode != modeAccount || all) {
		return shareFailure(command, errors.New("--hostname names one port's hostname with --domain"))
	}

	project, p, err := openRunningPrepared()
	if err != nil {
		return shareFailure(command, err)
	}
	targets := shareTargets(p)
	chosen := targets
	if all {
		if len(targets) == 0 {
			return shareFailure(command, errors.New("this project doesn't forward any ports, so there's nothing to share"))
		}
	} else {
		target, err := resolveTarget(targets, arguments[0])
		if err != nil {
			return shareFailure(command, err)
		}
		chosen = []shareTarget{target}
	}

	out := command.OutOrStdout()
	if !shareConfiguration.json {
		if all {
			fmt.Fprintf(out, "Sharing %d ports on the internet...\n", len(chosen))
		} else {
			fmt.Fprintf(out, "Sharing %s on the internet...\n", chosen[0].describe())
		}
	}
	ctx, cancel := context.WithTimeout(command.Context(), 4*time.Minute)
	defer cancel()
	host := remoteHost{project.server}
	var outcomes []shareOutcome
	switch mode {
	case modeQuick:
		outcomes = shareQuickLinks(ctx, host, project, p, chosen)
	case modeAccount:
		outcomes, err = shareOnAccount(ctx, host, api, project, p, chosen, targets)
	case modeTunnelToken:
		outcomes, err = shareWithTunnelToken(ctx, host, token, project, p, chosen)
	}
	if err != nil {
		return shareFailure(command, err)
	}
	return reportShared(command, outcomes, all, mode)
}

// shareQuickLinks shares targets with quick links, two at a time.
func shareQuickLinks(ctx context.Context, host share.Host, project *runningProject, p *prepared, targets []shareTarget) []shareOutcome {
	outcomes := make([]shareOutcome, len(targets))
	slots := make(chan struct{}, 2)
	var group sync.WaitGroup
	for i, target := range targets {
		group.Add(1)
		go func() {
			defer group.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			outcomes[i].target = target
			result, err := share.Start(ctx, host, &share.Spec{
				Project: p.plan.ProjectName, Directory: project.directory, ComposeFile: project.compose,
				Service: target.service, Port: target.port, LocalPort: target.localPort, KeepHost: shareConfiguration.keepHost,
			})
			if err != nil {
				outcomes[i].err = err
				return
			}
			outcomes[i].share, outcomes[i].existing = result.Share, result.Existing
			// A quick link is reported once it resolves, so that opening it
			// right away works (see share.WaitForDNS).
			if !result.Existing && len(result.Share.URLs) > 0 {
				share.WaitForDNS(ctx, strings.TrimPrefix(result.Share.URLs[0], "https://"))
			}
		}()
	}
	group.Wait()
	return outcomes
}

// shareOnAccount shares targets on a domain of a connected Cloudflare
// account.
func shareOnAccount(ctx context.Context, host share.Host, api share.API, project *runningProject, p *prepared, chosen, targets []shareTarget) ([]shareOutcome, error) {
	identity, err := hostIdentity(ctx, host)
	if err != nil {
		return nil, err
	}
	labels := defaultLabels(targets, p.plan.ProjectName)
	request := &share.DomainRequest{
		Project: p.plan.ProjectName, Directory: project.directory, ComposeFile: project.compose,
		HostIdentity: identity, Domain: strings.ToLower(strings.TrimSpace(shareConfiguration.domain)),
	}
	hostnames := map[string]shareTarget{}
	for _, target := range chosen {
		name := labels[target]
		if shareConfiguration.hostname != "" {
			name = shareConfiguration.hostname
		}
		hostname, err := share.Hostname(name, request.Domain)
		if err != nil {
			return nil, err
		}
		hostnames[hostname] = target
		request.Routes = append(request.Routes, share.RouteRequest{
			Hostname: hostname, Service: target.service, Port: target.port, LocalPort: target.localPort, KeepHost: shareConfiguration.keepHost,
		})
	}
	result, err := share.ShareOnDomain(ctx, host, api, request)
	if err != nil {
		return nil, err
	}
	var outcomes []shareOutcome
	for _, s := range result.Shares {
		outcomes = append(outcomes, shareOutcome{target: hostnames[s.Hostname], share: s, hostname: s.Hostname})
	}
	for _, problem := range result.Problems {
		outcomes = append(outcomes, shareOutcome{target: hostnames[problem.Hostname], err: errors.New(problem.Error), hostname: problem.Hostname})
	}
	// The new hostnames are reported once they resolve.
	for _, outcome := range outcomes {
		if outcome.share != nil {
			share.WaitForDNS(ctx, outcome.hostname)
		}
	}
	return outcomes, nil
}

// shareWithTunnelToken shares targets through the developer's tunnel, whose
// routes are set in the Cloudflare dashboard.
func shareWithTunnelToken(ctx context.Context, host share.Host, token *share.Token, project *runningProject, p *prepared, chosen []shareTarget) ([]shareOutcome, error) {
	var origins []string
	for _, target := range chosen {
		origins = append(origins, share.Origin(target.service, target.port))
	}
	result, err := share.StartWithTunnelToken(ctx, host, &share.TunnelSpec{
		Project: p.plan.ProjectName, Directory: project.directory, ComposeFile: project.compose, Token: token,
	}, origins)
	if err != nil {
		return nil, err
	}
	var outcomes []shareOutcome
	for _, target := range chosen {
		origin := share.Origin(target.service, target.port)
		found := false
		for _, s := range result.Shares {
			if share.Origin(s.Service, s.Port) == origin {
				s.LocalPort = target.localPort
				outcomes = append(outcomes, shareOutcome{target: target, share: s, existing: result.Existing, hostname: s.Hostname})
				found = true
			}
		}
		if !found {
			outcomes = append(outcomes, shareOutcome{target: target, err: fmt.Errorf(
				"none of the tunnel's public hostnames point at %s: add one in the Cloudflare dashboard with that service", origin)})
		}
	}
	return outcomes, nil
}

// reportShared prints what sharing did. With one port, its failure fails
// the command; with --all, the command fails only when nothing was shared.
func reportShared(command *cobra.Command, outcomes []shareOutcome, all bool, mode shareMode) error {
	out := command.OutOrStdout()
	var shared []shareOutcome
	var failed []shareOutcome
	for _, outcome := range outcomes {
		if outcome.err != nil {
			failed = append(failed, outcome)
		} else {
			shared = append(shared, outcome)
		}
	}
	if !all {
		if len(shared) == 0 {
			if len(failed) > 0 {
				return shareFailure(command, failed[0].err)
			}
			return shareFailure(command, errors.New("nothing was shared"))
		}
		if shareConfiguration.json {
			// One port has one share, except on a tunnel whose routes give
			// it several hostnames; the first one is reported.
			first := shared[0]
			return writeJSON(out, jsonShare{Share: first.share, Label: first.target.label, Existing: first.existing})
		}
	}
	if shareConfiguration.json {
		output := jsonShareAll{Shares: []jsonShare{}, Problems: []jsonShareProblem{}}
		for _, outcome := range shared {
			output.Shares = append(output.Shares, jsonShare{Share: outcome.share, Label: outcome.target.label, Existing: outcome.existing})
		}
		for _, outcome := range failed {
			output.Problems = append(output.Problems, jsonShareProblem{
				Label: outcome.target.label, LocalPort: outcome.target.localPort, Hostname: outcome.hostname, Error: outcome.err.Error(),
			})
		}
		if len(shared) == 0 {
			return shareFailure(command, nothingShared(failed))
		}
		return writeJSON(out, output)
	}
	for _, outcome := range shared {
		verb := "Shared"
		if outcome.existing {
			verb = "Already shared"
		}
		address := strings.Join(outcome.share.URLs, ", ")
		if address == "" {
			address = "(address not known yet; see \"eh share list\")"
		}
		fmt.Fprintf(out, "%s %s %s at %s\n", okMark, verb, outcome.target.label, color.CyanString(address))
	}
	for _, outcome := range failed {
		fmt.Fprintf(out, "%s Couldn't share %s: %v\n", errorMark, outcome.target.describe(), outcome.err)
	}
	if len(shared) == 0 {
		return nothingShared(failed)
	}
	fmt.Fprintln(out, "  Anyone with a link can open the app.")
	switch mode {
	case modeQuick:
		fmt.Fprintln(out, "  Quick links are temporary: they change if a share restarts. For stable addresses on your")
		fmt.Fprintln(out, "  own domain, connect a Cloudflare account (see \"eh share --help\").")
	case modeAccount:
		fmt.Fprintln(out, "  The project's tunnel serves its custom-domain shares from one connector.")
	}
	if all {
		fmt.Fprintln(out, "  Stop sharing with: eh share stop --all")
	} else {
		fmt.Fprintf(out, "  Stop sharing with: eh share stop %d\n", shared[0].target.localPort)
	}
	return nil
}

// nothingShared explains why no port was shared.
func nothingShared(failed []shareOutcome) error {
	if len(failed) == 1 {
		return failed[0].err
	}
	var reasons []string
	for _, outcome := range failed {
		reasons = append(reasons, outcome.target.label+": "+outcome.err.Error())
	}
	return fmt.Errorf("nothing was shared (%s)", strings.Join(reasons, "; "))
}

// openShares opens the running project and lists its shares, with the
// ports they're forwarded to.
func openShares(ctx context.Context) (*runningProject, *prepared, []*share.Share, error) {
	project, p, err := openRunningPrepared()
	if err != nil {
		return nil, nil, nil, err
	}
	shares, err := share.List(ctx, queryHost{project.server}, p.plan.ProjectName)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("unable to list shares: %w", err)
	}
	for _, s := range shares {
		if s.LocalPort != 0 {
			continue
		}
		for _, target := range shareTargets(p) {
			if target.service == s.Service && target.port == s.Port {
				s.LocalPort = target.localPort
			}
		}
	}
	return project, p, shares, nil
}

func shareListMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	ctx, cancel := context.WithTimeout(command.Context(), time.Minute)
	defer cancel()
	project, p, shares, err := openShares(ctx)
	if err != nil {
		return shareFailure(command, err)
	}
	targets := shareTargets(p)
	if shareConfiguration.json {
		output := jsonShares{Server: project.server, Shares: []jsonShare{}, Ports: []jsonSharePort{}}
		for _, s := range shares {
			output.Shares = append(output.Shares, jsonShare{Share: s, Label: labelOf(targets, s)})
		}
		labels := defaultLabels(targets, p.plan.ProjectName)
		for _, target := range targets {
			output.Ports = append(output.Ports, jsonSharePort{
				Label: target.label, Service: target.service, Port: target.port, LocalPort: target.localPort, HostLabel: labels[target],
			})
		}
		return writeJSON(out, output)
	}
	if len(shares) == 0 {
		fmt.Fprintln(out, "Nothing is shared. Share a port with \"eh share <port>\", or all of them with --all.")
		return nil
	}
	for _, s := range shares {
		mark := okMark
		switch s.State {
		case share.StateStarting, share.StateAppStopped:
			mark = warningMark
		case share.StateError:
			mark = errorMark
		}
		address := strings.Join(s.URLs, ", ")
		if address == "" {
			address = "(no address yet)"
		}
		fmt.Fprintf(out, "%s %-12s localhost:%-5d %s  %s\n", mark, labelOf(targets, s), s.LocalPort, color.CyanString(address), shareModeName(s))
		if s.Detail != "" {
			fmt.Fprintf(out, "    %s\n", s.Detail)
		}
	}
	return nil
}

// shareModeName describes how a share is made, for people.
func shareModeName(s *share.Share) string {
	switch {
	case s.Mode != share.ModeDomain:
		return "quick link"
	case s.Managed:
		return "custom domain"
	}
	return "custom domain (tunnel token)"
}

// selectShares picks shares by name, hostname, forwarded local port, app, or
// service.
func selectShares(shares []*share.Share, targets []shareTarget, names []string) ([]*share.Share, error) {
	var chosen []*share.Share
	for _, name := range names {
		found := false
		for _, s := range shares {
			port, _ := strconv.ParseUint(name, 10, 16)
			service, portText, withPort := strings.Cut(name, ":")
			matches := s.Name == name || s.Connector == name || (port != 0 && s.LocalPort == uint16(port)) ||
				(s.Service != "" && (s.Service == service || labelOf(targets, s) == service) && (!withPort || strconv.Itoa(int(s.Port)) == portText))
			if matches && !slices.Contains(chosen, s) {
				chosen, found = append(chosen, s), true
			}
		}
		if !found {
			return nil, fmt.Errorf("%q isn't shared (see \"eh share list\")", name)
		}
	}
	return chosen, nil
}

func shareStopMain(command *cobra.Command, arguments []string) error {
	out := command.OutOrStdout()
	all := shareConfiguration.all
	if len(arguments) == 0 && !all {
		return shareFailure(command, errors.New("name the shares to stop (a port, an app, or a hostname), or use --all"))
	}
	api, err := readAPI(command.InOrStdin())
	if err != nil {
		return shareFailure(command, err)
	}
	ctx, cancel := context.WithTimeout(command.Context(), 2*time.Minute)
	defer cancel()
	project, p, shares, err := openShares(ctx)
	if err != nil {
		return shareFailure(command, err)
	}
	targets := shareTargets(p)
	chosen := shares
	if !all {
		if chosen, err = selectShares(shares, targets, arguments); err != nil {
			return shareFailure(command, err)
		}
	}
	host := remoteHost{project.server}

	// Quick links stop with their connectors; a custom domain's shares stop
	// by removing their routes (through the account), or with the project's
	// connector.
	var connectors, hostnames []string
	stopped := []string{}
	var warnings []string
	tunnelConnector := ""
	managed, dashboard := false, false
	for _, s := range chosen {
		switch {
		case s.Mode != share.ModeDomain:
			connectors = append(connectors, s.Connector)
			stopped = append(stopped, s.Name)
		case s.Managed:
			managed, tunnelConnector = true, s.Connector
			if s.Hostname != "" {
				hostnames = append(hostnames, s.Hostname)
			}
		default:
			dashboard, tunnelConnector = true, s.Connector
		}
	}
	if dashboard && !all {
		return shareFailure(command, errors.New("this share's public hostname is set in the Cloudflare dashboard: remove it there, "+
			"or stop all of the project's shares with \"eh share stop --all\""))
	}
	if managed && api == nil && !all {
		return shareFailure(command, errors.New("stopping a share on a custom domain needs the Cloudflare account's API token "+
			"(--api-token-file or --api-token-stdin), to remove its hostname"))
	}
	if err := share.Stop(ctx, host, p.plan.ProjectName, connectors); err != nil {
		return shareFailure(command, err)
	}
	switch {
	case api != nil && (managed || all):
		identity, err := hostIdentity(ctx, host)
		if err != nil {
			return shareFailure(command, err)
		}
		stop := &share.DomainStop{Project: p.plan.ProjectName, HostIdentity: identity}
		if !all {
			stop.Hostnames = hostnames
		}
		removed, err := share.StopOnDomain(ctx, host, api, stop)
		stopped = append(stopped, removed...)
		if err != nil {
			if len(removed) == 0 {
				return shareFailure(command, err)
			}
			warnings = append(warnings, err.Error())
		}
		// A tunnel shared with a tunnel token stops with its connector.
		if dashboard {
			if err := share.Stop(ctx, host, p.plan.ProjectName, []string{tunnelConnector}); err != nil {
				return shareFailure(command, err)
			}
			for _, s := range chosen {
				if s.Mode == share.ModeDomain && !s.Managed {
					stopped = append(stopped, s.Name)
				}
			}
		}
	case tunnelConnector != "":
		if err := share.Stop(ctx, host, p.plan.ProjectName, []string{tunnelConnector}); err != nil {
			return shareFailure(command, err)
		}
		for _, s := range chosen {
			if s.Mode == share.ModeDomain {
				stopped = append(stopped, s.Name)
			}
		}
		if managed {
			warnings = append(warnings, "The project's tunnel stopped, but its hostnames and DNS records stay in your Cloudflare account "+
				"(they show an error) until you share again, or stop with the account's API token.")
		}
	}

	if shareConfiguration.json {
		return writeJSON(out, jsonShareStop{Stopped: stopped, Warnings: warnings})
	}
	if len(stopped) == 0 {
		fmt.Fprintln(out, "Nothing was shared.")
	}
	for _, name := range stopped {
		label := name
		for _, s := range chosen {
			if s.Name == name {
				label = labelOf(targets, s)
				if s.Hostname != "" {
					label += " (" + s.Hostname + ")"
				}
			}
		}
		fmt.Fprintf(out, "%s Stopped sharing %s.\n", okMark, label)
	}
	for _, warning := range warnings {
		fmt.Fprintf(out, "%s %s\n", warningMark, warning)
	}
	return nil
}

func shareMetricsMain(command *cobra.Command, arguments []string) error {
	out := command.OutOrStdout()
	ctx, cancel := context.WithTimeout(command.Context(), time.Minute)
	defer cancel()
	project, p, shares, err := openShares(ctx)
	if err != nil {
		return shareFailure(command, err)
	}
	targets := shareTargets(p)
	if len(arguments) > 0 {
		if shares, err = selectShares(shares, targets, arguments); err != nil {
			return shareFailure(command, err)
		}
	}
	results := share.CollectMetrics(ctx, queryHost{project.server}, shares)
	if shareConfiguration.json {
		return writeJSON(out, jsonShareMetrics{Metrics: results})
	}
	if len(results) == 0 {
		fmt.Fprintln(out, "Nothing is shared.")
		return nil
	}
	for _, result := range results {
		var served []string
		for _, s := range shares {
			if s.Connector == result.Name {
				served = append(served, labelOf(targets, s)+" "+strings.Join(s.URLs, ", "))
			}
		}
		fmt.Fprintf(out, "%s\n", strings.Join(served, "; "))
		if result.Metrics == nil {
			fmt.Fprintf(out, "  %s Metrics unavailable: %s\n", warningMark, result.Error)
			continue
		}
		m := result.Metrics
		fmt.Fprintf(out, "  Requests     %d (%d failed to reach the app), %d in progress\n", m.Requests, m.Errors, m.InFlight)
		if len(m.Responses) > 0 {
			var codes []string
			for _, code := range sortedKeys(m.Responses) {
				codes = append(codes, fmt.Sprintf("%s×%d", code, m.Responses[code]))
			}
			fmt.Fprintf(out, "  Responses    %s\n", strings.Join(codes, "  "))
		}
		fmt.Fprintf(out, "  Connections  %d to Cloudflare (%s)\n", m.Connections, strings.Join(m.Locations, ", "))
		fmt.Fprintf(out, "  Uptime       %s\n", (time.Duration(m.UptimeSeconds) * time.Second).String())
	}
	return nil
}

func shareDomainsMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	api, err := readAPI(command.InOrStdin())
	if err != nil {
		return shareFailure(command, err)
	}
	if api == nil {
		return shareFailure(command, errors.New("give the Cloudflare API token with --api-token-file or --api-token-stdin"))
	}
	ctx, cancel := context.WithTimeout(command.Context(), time.Minute)
	defer cancel()
	zones, err := api.Zones(ctx)
	if err != nil {
		return shareFailure(command, err)
	}
	if len(zones) == 0 {
		return shareFailure(command, fmt.Errorf("the Cloudflare API token can't use any active domain: give it %s and %s for your domain",
			cloudflare.PermissionZone, cloudflare.PermissionDNS))
	}
	checked := map[string]error{}
	output := jsonDomains{Domains: []jsonDomain{}}
	for _, zone := range zones {
		problem, known := checked[zone.Account.ID]
		if !known {
			problem = api.CanManageTunnels(ctx, zone.Account.ID)
			checked[zone.Account.ID] = problem
		}
		domain := jsonDomain{Name: zone.Name, Account: zone.Account, Tunnels: problem == nil}
		if problem != nil {
			domain.Problem = problem.Error()
		}
		output.Domains = append(output.Domains, domain)
	}
	if shareConfiguration.json {
		return writeJSON(out, output)
	}
	for _, domain := range output.Domains {
		if domain.Tunnels {
			fmt.Fprintf(out, "%s %s (%s)\n", okMark, domain.Name, domain.Account.Name)
		} else {
			fmt.Fprintf(out, "%s %s (%s): %s\n", errorMark, domain.Name, domain.Account.Name, domain.Problem)
		}
	}
	return nil
}

// ShareCommand shares a running app's ports on the internet.
var ShareCommand = &cobra.Command{
	Use:   "share [<port>|<app>|<service>:<port>]",
	Short: "Share running apps on the internet through Cloudflare",
	Long: `Make the running project's ports reachable on the internet over HTTPS,
through Cloudflare Tunnel, for demos, teammates, phones, and webhooks. The
ports keep working on localhost too.

Name a port as it's forwarded to this computer (3000), by its app (web), or
by service and container port (web:5173); or share them all with --all.
Without either, the shares are listed.

Quick link (the default): a temporary address on trycloudflare.com, with no
account. Each port gets its own connector and address, which changes if the
share restarts.

Custom domain: stable addresses on a domain in your Cloudflare account. The
project gets one tunnel and one connector, with a hostname per port (by
default <app>-<project>.<domain>). Create an API token in the Cloudflare
dashboard (My Profile, API Tokens) with these permissions, for your account
and domain:

  Account · Cloudflare Tunnel · Edit
  Zone · DNS · Edit
  Zone · Zone · Read

and share with it. Elsehost creates the tunnel, its routes, and DNS records,
and removes them when sharing stops. It never changes DNS records it didn't
create.

  eh share --all --domain example.com --api-token-file ~/cf-token

Or use a tunnel you made in the dashboard, with its tunnel token, and route
its public hostnames to the services (such as http://web:5173) there:

  eh share 3000 --token-file ~/tunnel-token

Tokens are read from files or standard input, never from arguments.

Anyone with a link can open the app, so share only what you mean to, and stop
sharing when you're done. Stopping the project stops its connectors; a custom
domain's hostnames stay in your account until you share again or stop them
with the API token.`,
	Example: `  eh share 3000
  eh share --all
  eh share web --domain example.com --hostname demo --api-token-file ~/cf-token
  eh share domains --api-token-file ~/cf-token
  eh share list
  eh share stop 3000
  eh share stop --all --api-token-file ~/cf-token`,
	Args:         cobra.MaximumNArgs(1),
	RunE:         recorded(shareMain, func() bool { return !shareConfiguration.json }),
	SilenceUsage: true,
}

var shareListCommand = &cobra.Command{
	Use:          "list",
	Short:        "List the project's shares and their addresses",
	Args:         cobra.NoArgs,
	RunE:         shareListMain,
	SilenceUsage: true,
}

var shareStopCommand = &cobra.Command{
	Use:   "stop [<port>|<app>|<hostname>...]",
	Short: "Stop sharing ports",
	Long: `Stop sharing ports, or all of them with --all.

A share on a custom domain of a connected account stops by removing its
hostname and DNS record, which needs the account's API token; the last one
also removes the project's tunnel. Without the token, --all stops the
project's connector and leaves the hostnames in your account.`,
	RunE:         recorded(shareStopMain, func() bool { return !shareConfiguration.json }),
	SilenceUsage: true,
}

var shareMetricsCommand = &cobra.Command{
	Use:          "metrics [<port>|<app>|<hostname>...]",
	Short:        "Show how much shares are used, per connector",
	RunE:         shareMetricsMain,
	SilenceUsage: true,
}

var shareDomainsCommand = &cobra.Command{
	Use:          "domains",
	Short:        "List the domains a Cloudflare API token can share on",
	Args:         cobra.NoArgs,
	RunE:         shareDomainsMain,
	SilenceUsage: true,
}

func init() {
	ShareCommand.AddCommand(shareListCommand, shareStopCommand, shareMetricsCommand, shareDomainsCommand)
	persistent := ShareCommand.PersistentFlags()
	persistent.BoolVar(&shareConfiguration.json, "json", false, "Print machine-readable output")
	persistent.StringVar(&shareConfiguration.apiTokenFile, "api-token-file", "", "Use the Cloudflare API token in this file")
	persistent.BoolVar(&shareConfiguration.apiTokenStdin, "api-token-stdin", false, "Read a Cloudflare API token from standard input")
	flags := ShareCommand.Flags()
	flags.BoolVar(&shareConfiguration.all, "all", false, "Share every port the project forwards")
	flags.StringVar(&shareConfiguration.domain, "domain", "", "Share on this domain of the Cloudflare account (needs an API token)")
	flags.StringVar(&shareConfiguration.hostname, "hostname", "", "The public hostname, one name under --domain (default <app>-<project>)")
	flags.StringVar(&shareConfiguration.tokenFile, "token-file", "", "Share through the tunnel whose token is in this file")
	flags.BoolVar(&shareConfiguration.tokenStdin, "token-stdin", false, "Share through the tunnel whose token is read from standard input")
	flags.BoolVar(&shareConfiguration.keepHost, "keep-host", false, "Pass the public hostname to the app as the Host header")
	shareStopCommand.Flags().BoolVar(&shareConfiguration.all, "all", false, "Stop every share of the project")
}
