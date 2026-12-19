// Copyright (c) 2026 RocketByte. All rights reserved.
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
	"time"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/remote"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/share"
)

// ---------------------------------------------------------------------------
// offload share: make a running app reachable on the internet.
// ---------------------------------------------------------------------------

// shareConfiguration stores the share commands' flags.
var shareConfiguration struct {
	json       bool
	tokenFile  string
	tokenStdin bool
	keepHost   bool
	all        bool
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

// shareTarget is a port that can be shared.
type shareTarget struct {
	// label names what listens on the port: an app or a service.
	label string
	// service and port are the Compose service and container port.
	service string
	port    uint16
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
		targets = append(targets, shareTarget{label: label, service: forward.Service, port: port, localPort: forward.LocalPort})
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

// readToken reads a tunnel token from a file or standard input. Tokens are
// never accepted as arguments, which other users can see.
func readToken(in io.Reader) (*share.Token, error) {
	var data []byte
	var err error
	switch {
	case shareConfiguration.tokenFile != "" && shareConfiguration.tokenStdin:
		return nil, errors.New("use either --token-file or --token-stdin")
	case shareConfiguration.tokenFile != "":
		data, err = os.ReadFile(shareConfiguration.tokenFile)
	case shareConfiguration.tokenStdin:
		data, err = io.ReadAll(io.LimitReader(in, 64*1024))
	default:
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("unable to read the tunnel token: %w", err)
	}
	return share.ParseToken(string(data))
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
}

// jsonShareStop is the output of "offload share stop --json".
type jsonShareStop struct {
	Stopped []string `json:"stopped"`
}

// jsonShareMetrics is the output of "offload share metrics --json".
type jsonShareMetrics struct {
	Metrics []share.ShareMetrics `json:"metrics"`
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
	return s.Service
}

func shareMain(command *cobra.Command, arguments []string) error {
	if len(arguments) == 0 {
		return shareListMain(command, arguments)
	}
	out := command.OutOrStdout()
	token, err := readToken(command.InOrStdin())
	if err != nil {
		return shareFailure(command, err)
	}
	project, p, err := openRunningPrepared()
	if err != nil {
		return shareFailure(command, err)
	}
	targets := shareTargets(p)
	target, err := resolveTarget(targets, arguments[0])
	if err != nil {
		return shareFailure(command, err)
	}
	spec := &share.Spec{
		Project:     p.plan.ProjectName,
		Directory:   project.directory,
		ComposeFile: project.compose,
		Service:     target.service,
		Port:        target.port,
		LocalPort:   target.localPort,
		Mode:        share.ModeQuick,
		Token:       token,
		KeepHost:    shareConfiguration.keepHost,
	}
	if token != nil {
		spec.Mode = share.ModeDomain
	}
	if !shareConfiguration.json {
		fmt.Fprintf(out, "Sharing %s on the internet...\n", target.describe())
	}
	ctx, cancel := context.WithTimeout(command.Context(), 3*time.Minute)
	defer cancel()
	result, err := share.Start(ctx, remoteHost{project.server}, spec)
	if err != nil {
		return shareFailure(command, err)
	}
	// A quick link is reported once it resolves, so that opening it right
	// away works (see share.WaitForDNS).
	if spec.Mode == share.ModeQuick && !result.Existing && len(result.Share.URLs) > 0 {
		hostname := strings.TrimPrefix(result.Share.URLs[0], "https://")
		if !share.WaitForDNS(ctx, hostname) && !shareConfiguration.json {
			fmt.Fprintf(out, "%s The link may take a minute to work everywhere.\n", warningMark)
		}
	}
	if shareConfiguration.json {
		return writeJSON(out, jsonShare{Share: result.Share, Label: target.label, Existing: result.Existing})
	}
	verb := "Shared"
	if result.Existing {
		verb = "Already shared"
	}
	fmt.Fprintf(out, "%s %s %s at %s\n", okMark, verb, target.label, color.CyanString(strings.Join(result.Share.URLs, ", ")))
	if len(result.Share.URLs) == 0 {
		fmt.Fprintln(out, "  Its address isn't known yet; see it with \"offload share list\".")
	}
	fmt.Fprintln(out, "  Anyone with the link can open it.")
	if spec.Mode == share.ModeQuick {
		fmt.Fprintln(out, "  It's a temporary quick link: it changes if the share restarts. For a stable address on your")
		fmt.Fprintln(out, "  own domain, share with a Cloudflare tunnel token (--token-file).")
	}
	fmt.Fprintf(out, "  Stop sharing with: offload share stop %d\n", target.localPort)
	return nil
}

// openShares opens the running project and lists its shares.
func openShares(ctx context.Context) (*runningProject, *prepared, []*share.Share, error) {
	project, p, err := openRunningPrepared()
	if err != nil {
		return nil, nil, nil, err
	}
	shares, err := share.List(ctx, remoteHost{project.server}, p.plan.ProjectName)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("unable to list shares: %w", err)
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
		output := jsonShares{Server: project.server, Shares: []jsonShare{}}
		for _, s := range shares {
			output.Shares = append(output.Shares, jsonShare{Share: s, Label: labelOf(targets, s)})
		}
		return writeJSON(out, output)
	}
	if len(shares) == 0 {
		fmt.Fprintln(out, "Nothing is shared. Share a port with \"offload share <port>\".")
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
		fmt.Fprintf(out, "%s %-12s localhost:%-5d %s  %s\n", mark, labelOf(targets, s), s.LocalPort, color.CyanString(address), shareModeName(s.Mode))
		if s.Detail != "" {
			fmt.Fprintf(out, "    %s\n", s.Detail)
		}
	}
	return nil
}

// shareModeName describes a mode for people.
func shareModeName(mode share.Mode) string {
	if mode == share.ModeDomain {
		return "your domain"
	}
	return "quick link"
}

// selectShares picks shares by name, forwarded local port, app, or service.
func selectShares(shares []*share.Share, targets []shareTarget, names []string) ([]*share.Share, error) {
	var chosen []*share.Share
	for _, name := range names {
		found := false
		for _, s := range shares {
			port, _ := strconv.ParseUint(name, 10, 16)
			service, portText, withPort := strings.Cut(name, ":")
			matches := s.Name == name || (port != 0 && s.LocalPort == uint16(port)) ||
				((s.Service == service || labelOf(targets, s) == service) && (!withPort || strconv.Itoa(int(s.Port)) == portText))
			if matches && !slices.Contains(chosen, s) {
				chosen, found = append(chosen, s), true
			}
		}
		if !found {
			return nil, fmt.Errorf("%q isn't shared (see \"offload share list\")", name)
		}
	}
	return chosen, nil
}

func shareStopMain(command *cobra.Command, arguments []string) error {
	out := command.OutOrStdout()
	if len(arguments) == 0 && !shareConfiguration.all {
		return shareFailure(command, errors.New("name the shares to stop (a port, an app, or a share name), or use --all"))
	}
	ctx, cancel := context.WithTimeout(command.Context(), time.Minute)
	defer cancel()
	project, p, shares, err := openShares(ctx)
	if err != nil {
		return shareFailure(command, err)
	}
	chosen := shares
	if !shareConfiguration.all {
		if chosen, err = selectShares(shares, shareTargets(p), arguments); err != nil {
			return shareFailure(command, err)
		}
	}
	names := []string{}
	for _, s := range chosen {
		names = append(names, s.Name)
	}
	if err := share.Stop(ctx, remoteHost{project.server}, p.plan.ProjectName, names); err != nil {
		return shareFailure(command, err)
	}
	if shareConfiguration.json {
		return writeJSON(out, jsonShareStop{Stopped: names})
	}
	if len(names) == 0 {
		fmt.Fprintln(out, "Nothing was shared.")
		return nil
	}
	for _, s := range chosen {
		fmt.Fprintf(out, "%s Stopped sharing %s.\n", okMark, labelOf(shareTargets(p), s))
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
	results := share.CollectMetrics(ctx, remoteHost{project.server}, shares)
	if shareConfiguration.json {
		return writeJSON(out, jsonShareMetrics{Metrics: results})
	}
	if len(results) == 0 {
		fmt.Fprintln(out, "Nothing is shared.")
		return nil
	}
	for i, result := range results {
		fmt.Fprintf(out, "%s (%s)\n", labelOf(targets, shares[i]), strings.Join(shares[i].URLs, ", "))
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

// ShareCommand shares a running app's port on the internet.
var ShareCommand = &cobra.Command{
	Use:   "share [<port>|<app>|<service>:<port>]",
	Short: "Share a running app on the internet through Cloudflare",
	Long: `Make one of the running project's ports reachable on the internet over HTTPS,
through a Cloudflare Tunnel, for demos, teammates, phones, and webhooks. The
port keeps working on localhost too.

Name the port as it's forwarded to this computer (3000), by its app (web), or
by service and container port (web:5173). Without one, the shares are listed.

By default you get a temporary quick link on trycloudflare.com, with no
account. For a stable address on your own domain, create a tunnel in the
Cloudflare dashboard, route a public hostname to the service it names (for
example http://web:5173), and share with its token:

  offload share 3000 --token-file ~/tunnel-token

Anyone with a link can open the app, so share only what you mean to, and stop
sharing when you're done. Stopping the project stops its shares.`,
	Example: `  offload share 3000
  offload share api:8000 --token-file ./token
  offload share list
  offload share stop 3000`,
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
	Use:          "stop [<port>|<app>|<share>...]",
	Short:        "Stop sharing ports",
	RunE:         recorded(shareStopMain, func() bool { return !shareConfiguration.json }),
	SilenceUsage: true,
}

var shareMetricsCommand = &cobra.Command{
	Use:          "metrics [<port>|<app>|<share>...]",
	Short:        "Show how much shares are used",
	RunE:         shareMetricsMain,
	SilenceUsage: true,
}

func init() {
	ShareCommand.AddCommand(shareListCommand, shareStopCommand, shareMetricsCommand)
	ShareCommand.PersistentFlags().BoolVar(&shareConfiguration.json, "json", false, "Print machine-readable output")
	flags := ShareCommand.Flags()
	flags.StringVar(&shareConfiguration.tokenFile, "token-file", "", "Share on your domain with the Cloudflare tunnel token in this file")
	flags.BoolVar(&shareConfiguration.tokenStdin, "token-stdin", false, "Share on your domain with a Cloudflare tunnel token read from standard input")
	flags.BoolVar(&shareConfiguration.keepHost, "keep-host", false, "Pass the public hostname to the app as the Host header (quick links)")
	shareStopCommand.Flags().BoolVar(&shareConfiguration.all, "all", false, "Stop every share of the project")
}
