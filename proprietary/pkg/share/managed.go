// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/cloudflare"
)

// API is what sharing on a connected Cloudflare account needs from
// Cloudflare's API (see cloudflare.Client).
type API interface {
	Zones(ctx context.Context) ([]cloudflare.Zone, error)
	FindZone(ctx context.Context, name string) (*cloudflare.Zone, error)
	FindTunnel(ctx context.Context, account, name string) (*cloudflare.Tunnel, error)
	CreateTunnel(ctx context.Context, account, name string) (*cloudflare.Tunnel, error)
	TunnelToken(ctx context.Context, account, tunnel string) (string, error)
	DeleteTunnel(ctx context.Context, account, tunnel string) error
	Configuration(ctx context.Context, account, tunnel string) (*cloudflare.TunnelConfiguration, error)
	SetConfiguration(ctx context.Context, account, tunnel string, configuration *cloudflare.TunnelConfiguration) error
	Records(ctx context.Context, zone, name string) ([]cloudflare.Record, error)
	CreateTunnelRecord(ctx context.Context, zone, name, tunnel, comment string) (*cloudflare.Record, error)
	PointRecord(ctx context.Context, zone, record, tunnel, comment string) error
	DeleteRecord(ctx context.Context, zone, record string) error
}

// recordPrefix starts the comment of DNS records Offload creates. Offload
// only changes records with it.
const recordPrefix = "offload:"

// catchAll is the last rule of every tunnel: requests for other hostnames
// get a 404.
const catchAll = "http_status:404"

// labelPattern matches one DNS label.
var labelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// TunnelName names a project's tunnel on a host. The host's identity
// ("user@hostname", see HostIdentityScript) is hashed, so that the same
// project on two hosts gets two tunnels, without naming the host.
func TunnelName(project, hostIdentity string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(hostIdentity) + "\x00" + project))
	return "offload-" + project + "-" + hex.EncodeToString(sum[:4])
}

// Label turns text, such as an app's name, into a DNS label.
func Label(text string) string {
	var label strings.Builder
	dash := false
	for _, r := range strings.ToLower(text) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			label.WriteRune(r)
			dash = false
		} else if !dash && label.Len() > 0 {
			label.WriteByte('-')
			dash = true
		}
	}
	result := strings.Trim(label.String(), "-")
	if len(result) > 63 {
		result = strings.Trim(result[:63], "-")
	}
	return result
}

// Hostname returns the hostname for a label under a domain, or checks that a
// hostname is one label under it: Cloudflare's free certificates cover only
// one level of subdomains.
func Hostname(text, domain string) (string, error) {
	text, domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(text), ".")), strings.ToLower(domain)
	label := strings.TrimSuffix(text, "."+domain)
	if label == text && strings.Contains(text, ".") {
		return "", fmt.Errorf("%s isn't on %s", text, domain)
	}
	if !labelPattern.MatchString(label) {
		return "", fmt.Errorf("%q can't be a hostname on %s: use one name of letters, digits, and dashes, such as api.%s "+
			"(Cloudflare's free certificates don't cover deeper names, such as a.b.%s)", text, domain, domain, domain)
	}
	return label + "." + domain, nil
}

// RouteRequest is a port to share on a custom domain.
type RouteRequest struct {
	// Hostname is the public hostname, one label under the domain.
	Hostname string
	// Service and Port are the Compose service and container port.
	Service string
	Port    uint16
	// LocalPort is the port forwarded to this computer, which the app sees
	// in the Host header unless KeepHost.
	LocalPort uint16
	KeepHost  bool
}

// service returns the route's service: the app's proxy (see ProxyImage), or
// the app itself when the public hostname is kept.
func (r RouteRequest) service(project string) string {
	if !r.KeepHost {
		if origin, err := ProxyOrigin(project, r.Service, r.Port); err == nil {
			return origin
		}
	}
	return Origin(r.Service, r.Port)
}

// DomainRequest asks to share ports on a domain of a connected account.
type DomainRequest struct {
	// Project, Directory, and ComposeFile locate the project on the host.
	Project, Directory, ComposeFile string
	// HostIdentity identifies the host (see HostIdentityScript).
	HostIdentity string
	// Domain is the Cloudflare zone, such as "example.com".
	Domain string
	// Routes are the ports to share.
	Routes []RouteRequest
}

// Problem is a port or hostname that couldn't be shared or stopped.
type Problem struct {
	Hostname string `json:"hostname,omitempty"`
	Service  string `json:"service,omitempty"`
	Port     uint16 `json:"port,omitempty"`
	Error    string `json:"error"`
}

// DomainResult is what sharing on a domain did.
type DomainResult struct {
	// Shares are the shares now served, of those requested.
	Shares []*Share
	// Problems are the requested ports that weren't shared.
	Problems []Problem
}

// existingConnector returns the project's connector on the host, if any.
func existingConnector(ctx context.Context, host Host, project string) (*Share, error) {
	script, err := ListScript(project)
	if err != nil {
		return nil, err
	}
	output, err := host.Run(ctx, script)
	if err != nil {
		return nil, fmt.Errorf("unable to list shares: %w", err)
	}
	name, _ := TunnelContainerName(project)
	for _, share := range ParseList(output) {
		if share.Connector == name {
			return share, nil
		}
	}
	return nil, nil
}

// ShareOnDomain shares ports on a domain of a connected Cloudflare account:
// it finds or creates the project's tunnel, points a DNS record at it for
// each hostname, adds the hostnames' routes, and runs the project's
// connector. Hostnames whose DNS name is already used by a record Offload
// didn't create are reported as problems and left alone.
func ShareOnDomain(ctx context.Context, host Host, api API, request *DomainRequest) (*DomainResult, error) {
	if len(request.Routes) == 0 {
		return nil, errors.New("nothing to share")
	}
	seen := map[string]bool{}
	for i, route := range request.Routes {
		hostname, err := Hostname(route.Hostname, request.Domain)
		if err != nil {
			return nil, err
		}
		if seen[hostname] {
			return nil, fmt.Errorf("%s is requested twice", hostname)
		}
		seen[hostname] = true
		request.Routes[i].Hostname = hostname
		if !namePattern.MatchString(route.Service) || route.Port == 0 {
			return nil, fmt.Errorf("unsupported service %q", route.Service)
		}
	}
	if err := validateLocation(request.Directory, request.ComposeFile); err != nil {
		return nil, err
	}

	zone, err := api.FindZone(ctx, request.Domain)
	if err != nil {
		return nil, err
	}
	account := zone.Account.ID
	name := TunnelName(request.Project, request.HostIdentity)
	tunnel, err := api.FindTunnel(ctx, account, name)
	if err != nil {
		return nil, err
	}

	// The project's connector can run one tunnel: the developer's own one
	// (shared with a tunnel token) has to stop first.
	connector, err := existingConnector(ctx, host, request.Project)
	if err != nil {
		return nil, err
	}
	if connector != nil && (!connector.Managed || tunnel == nil || connector.TunnelID != tunnel.ID) {
		return nil, errors.New("this project's custom domain already runs another Cloudflare tunnel: stop sharing it first (offload share stop --all), then share again")
	}

	if tunnel == nil {
		if tunnel, err = api.CreateTunnel(ctx, account, name); err != nil {
			return nil, err
		}
	}
	comment := recordPrefix + name + " (created by Offload; it's removed when the share stops)"

	// The apps' proxies first: an app that doesn't run isn't routed.
	result := &DomainResult{}
	ready, err := startProxies(ctx, host, request, result)
	if err != nil {
		return nil, err
	}

	// Then DNS: a hostname whose record isn't Offload's isn't routed.
	var routed []RouteRequest
	var created []cloudflare.Record
	for _, route := range ready {
		record, err := pointRecord(ctx, api, zone.ID, route.Hostname, name, tunnel.ID, comment)
		if err != nil {
			result.Problems = append(result.Problems, Problem{Hostname: route.Hostname, Service: route.Service, Port: route.Port, Error: err.Error()})
			continue
		}
		if record != nil {
			created = append(created, *record)
		}
		routed = append(routed, route)
	}
	routedHostnames := map[string]bool{}
	for _, route := range routed {
		routedHostnames[route.Hostname] = true
	}
	if len(routed) == 0 {
		cleanUpEmptyTunnel(ctx, api, account, tunnel.ID)
		PruneProxies(ctx, host, request.Project, nil)
		return result, nil
	}
	undoRecords := func() {
		for _, record := range created {
			api.DeleteRecord(context.WithoutCancel(ctx), zone.ID, record.ID)
		}
		PruneProxies(ctx, host, request.Project, routedHostnames)
	}

	// Then the routes, in one configuration change.
	configuration, err := api.Configuration(ctx, account, tunnel.ID)
	if err != nil {
		undoRecords()
		return nil, err
	}
	for _, route := range routed {
		configuration.Ingress = withRule(configuration.Ingress, ruleFor(request.Project, route))
	}
	if err := api.SetConfiguration(ctx, account, tunnel.ID, configuration); err != nil {
		undoRecords()
		return nil, err
	}
	undoRoutes := func() {
		removeRoutes(context.WithoutCancel(ctx), api, account, tunnel.ID, routedHostnames)
		undoRecords()
	}

	// Then the connector, which gets the routes from Cloudflare.
	value, err := api.TunnelToken(ctx, account, tunnel.ID)
	if err != nil {
		undoRoutes()
		return nil, err
	}
	token, err := ParseToken(value)
	if err != nil {
		undoRoutes()
		return nil, errors.New("cloudflare returned an unexpected tunnel token")
	}
	started, err := StartTunnel(ctx, host, &TunnelSpec{
		Project: request.Project, Directory: request.Directory, ComposeFile: request.ComposeFile,
		Token: token, Managed: true, Account: account,
	})
	if err != nil {
		undoRoutes()
		return nil, err
	}
	routes, err := WaitForRoutes(ctx, host, started, func(routes []Route) bool {
		for _, route := range routed {
			if !hasRoute(routes, request.Project, route) {
				return false
			}
		}
		return true
	})
	if err != nil && !errors.Is(err, errRoutesPending) {
		if !started.Existing {
			if stop, scriptErr := StopScript(request.Project, []string{started.Name}); scriptErr == nil {
				host.Run(context.WithoutCancel(ctx), stop)
			}
		}
		undoRoutes()
		return nil, err
	}

	base := &Share{
		Connector: started.Name, Mode: ModeDomain, TunnelID: tunnel.ID, Managed: true, Account: account,
		State: StateLive, StartedAt: time.Now().UTC(), MetricsAddress: started.MetricsAddress, containerState: "running",
	}
	for _, route := range routed {
		share := *base
		share.Name, share.Hostname = route.Hostname, route.Hostname
		share.Service, share.Port, share.LocalPort = route.Service, route.Port, route.LocalPort
		share.URLs = []string{"https://" + route.Hostname}
		if !hasRoute(routes, request.Project, route) {
			share.State, share.Detail = StateStarting, "Cloudflare is sending the new route to the connector."
		}
		result.Shares = append(result.Shares, &share)
	}
	return result, nil
}

// hasRoute tells whether a connector's routes include a requested route.
func hasRoute(routes []Route, project string, request RouteRequest) bool {
	for _, route := range routes {
		if strings.EqualFold(route.Hostname, request.Hostname) && strings.TrimRight(strings.ToLower(route.Service), "/") == request.service(project) {
			return true
		}
	}
	return false
}

// ruleFor returns a route's ingress rule. The app's proxy sets what the app
// sees, so the rule sets nothing more.
func ruleFor(project string, route RouteRequest) cloudflare.IngressRule {
	return cloudflare.IngressRule{Hostname: route.Hostname, Service: route.service(project)}
}

// startProxies starts the proxies of the requested routes that need one, and
// returns the routes that can be served; the others are added to result's
// problems.
func startProxies(ctx context.Context, host Host, request *DomainRequest, result *DomainResult) ([]RouteRequest, error) {
	var targets []Target
	for _, route := range request.Routes {
		if !route.KeepHost {
			targets = append(targets, Target{Service: route.Service, Port: route.Port, LocalPort: route.LocalPort})
		}
	}
	if len(targets) == 0 {
		return request.Routes, nil
	}
	script, err := ProxiesScript(request.Project, request.Directory, request.ComposeFile, targets)
	if err != nil {
		return nil, err
	}
	output, err := host.Run(ctx, script)
	if err != nil {
		return nil, fmt.Errorf("unable to start sharing: %w", err)
	}
	running, problems := parseProxies(output)
	var ready []RouteRequest
	for _, route := range request.Routes {
		if route.KeepHost || running[targetKey(route.Service, route.Port)] {
			ready = append(ready, route)
			continue
		}
		cause := (&Started{Problem: problems[route.Service]}).problem(route.Service)
		if cause == nil {
			cause = fmt.Errorf("unable to start sharing %s: unexpected output from the host: %s", route.Service, lastLines(output, 3))
		}
		result.Problems = append(result.Problems, Problem{Hostname: route.Hostname, Service: route.Service, Port: route.Port, Error: cause.Error()})
	}
	return ready, nil
}

// withRule returns rules with rule in place of any rule for its hostname,
// before the catch-all, which ends the rules.
func withRule(rules []cloudflare.IngressRule, rule cloudflare.IngressRule) []cloudflare.IngressRule {
	var result []cloudflare.IngressRule
	for _, existing := range rules {
		if existing.Hostname == "" || strings.EqualFold(existing.Hostname, rule.Hostname) {
			continue
		}
		result = append(result, existing)
	}
	return append(result, rule, cloudflare.IngressRule{Service: catchAll})
}

// pointRecord makes a hostname's DNS name point at the tunnel: it creates a
// proxied CNAME, or updates one this tunnel's earlier share created. It
// returns the record it created, if any. A name that has any other record is
// refused.
func pointRecord(ctx context.Context, api API, zone, hostname, tunnelName, tunnel, comment string) (*cloudflare.Record, error) {
	records, err := api.Records(ctx, zone, hostname)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		ours := record.Type == "CNAME" && strings.HasPrefix(record.Comment, recordPrefix+tunnelName+" ")
		if !ours {
			return nil, fmt.Errorf("%s already has a DNS record (%s) that Offload didn't create, so it was left alone: choose another hostname", hostname, record.Type)
		}
	}
	if len(records) == 1 {
		if records[0].Content == cloudflare.TunnelTarget(tunnel) && records[0].Proxied {
			return nil, nil
		}
		return nil, api.PointRecord(ctx, zone, records[0].ID, tunnel, comment)
	}
	return api.CreateTunnelRecord(ctx, zone, hostname, tunnel, comment)
}

// removeRoutes removes the rules of hostnames from a tunnel (all of its
// hostname rules when hostnames is nil), and returns the hostnames whose
// rules were removed and how many remain.
func removeRoutes(ctx context.Context, api API, account, tunnel string, hostnames map[string]bool) ([]string, int, error) {
	configuration, err := api.Configuration(ctx, account, tunnel)
	if err != nil {
		return nil, 0, err
	}
	var kept []cloudflare.IngressRule
	var removed []string
	for _, rule := range configuration.Ingress {
		switch {
		case rule.Hostname == "":
		case hostnames == nil || hostnames[strings.ToLower(rule.Hostname)]:
			removed = append(removed, strings.ToLower(rule.Hostname))
		default:
			kept = append(kept, rule)
		}
	}
	remaining := len(kept)
	if len(removed) == 0 {
		return nil, remaining, nil
	}
	configuration.Ingress = append(kept, cloudflare.IngressRule{Service: catchAll})
	if err := api.SetConfiguration(ctx, account, tunnel, configuration); err != nil {
		return nil, 0, err
	}
	return removed, remaining, nil
}

// cleanUpEmptyTunnel deletes a tunnel that has no routes.
func cleanUpEmptyTunnel(ctx context.Context, api API, account, tunnel string) {
	configuration, err := api.Configuration(ctx, account, tunnel)
	if err != nil {
		return
	}
	for _, rule := range configuration.Ingress {
		if rule.Hostname != "" {
			return
		}
	}
	api.DeleteTunnel(context.WithoutCancel(ctx), account, tunnel)
}

// DomainStop asks to stop shares on a connected account's domains.
type DomainStop struct {
	// Project is the Compose project name.
	Project string
	// HostIdentity identifies the host (see HostIdentityScript).
	HostIdentity string
	// Hostnames are the hostnames to stop; nil stops all of them.
	Hostnames []string
}

// StopOnDomain stops shares on a connected account: it removes their routes
// and the DNS records Offload created for them, and when no route remains,
// the project's connector and its tunnel. It works whether or not the
// connector runs. It returns the hostnames that stopped.
func StopOnDomain(ctx context.Context, host Host, api API, stop *DomainStop) ([]string, error) {
	name := TunnelName(stop.Project, stop.HostIdentity)
	connector, err := existingConnector(ctx, host, stop.Project)
	if err != nil {
		return nil, err
	}

	// The tunnel's account is on its connector; without one, it's looked for
	// in the accounts of the token's zones.
	zones, err := api.Zones(ctx)
	if err != nil {
		return nil, err
	}
	var account string
	var tunnel *cloudflare.Tunnel
	if connector != nil && connector.Managed && connector.Account != "" {
		account = connector.Account
		if tunnel, err = api.FindTunnel(ctx, account, name); err != nil {
			return nil, err
		}
	} else {
		checked := map[string]bool{}
		for _, zone := range zones {
			if checked[zone.Account.ID] {
				continue
			}
			checked[zone.Account.ID] = true
			found, err := api.FindTunnel(ctx, zone.Account.ID, name)
			if err != nil {
				return nil, err
			}
			if found != nil {
				account, tunnel = zone.Account.ID, found
				break
			}
		}
	}
	if tunnel == nil {
		// Nothing is shared through the account; a leftover connector is
		// still removed.
		if connector != nil && connector.Managed && stop.Hostnames == nil {
			return nil, Stop(ctx, host, stop.Project, []string{connector.Connector})
		}
		if stop.Hostnames != nil {
			return nil, fmt.Errorf("%s isn't shared through this Cloudflare account", strings.Join(stop.Hostnames, ", "))
		}
		return nil, nil
	}

	var wanted map[string]bool
	if stop.Hostnames != nil {
		wanted = map[string]bool{}
		for _, hostname := range stop.Hostnames {
			wanted[strings.ToLower(hostname)] = true
		}
	}
	removed, remaining, err := removeRoutes(ctx, api, account, tunnel.ID, wanted)
	if err != nil {
		return nil, err
	}
	if wanted != nil && len(removed) < len(wanted) {
		for _, hostname := range removed {
			delete(wanted, hostname)
		}
		var missing []string
		for hostname := range wanted {
			missing = append(missing, hostname)
		}
		if len(removed) == 0 {
			return nil, fmt.Errorf("%s isn't shared", strings.Join(missing, ", "))
		}
	}

	// The records Offload created for them.
	var problems []string
	for _, hostname := range removed {
		zone := zoneOf(zones, hostname)
		if zone == nil {
			continue
		}
		records, err := api.Records(ctx, zone.ID, hostname)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		for _, record := range records {
			if record.Type == "CNAME" && strings.HasPrefix(record.Comment, recordPrefix+name+" ") {
				if err := api.DeleteRecord(ctx, zone.ID, record.ID); err != nil {
					problems = append(problems, err.Error())
				}
			}
		}
	}

	// The last route takes the connector and the tunnel with it; otherwise,
	// the proxies only removed routes used go.
	if remaining > 0 {
		gone := map[string]bool{}
		for _, hostname := range removed {
			gone[strings.ToLower(hostname)] = true
		}
		PruneProxies(ctx, host, stop.Project, gone)
	}
	if remaining == 0 {
		if connector != nil {
			if err := Stop(ctx, host, stop.Project, []string{connector.Connector}); err != nil {
				return removed, err
			}
		}
		if err := api.DeleteTunnel(ctx, account, tunnel.ID); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if len(problems) > 0 {
		return removed, fmt.Errorf("the shares stopped, but cleaning up in Cloudflare didn't finish: %s", strings.Join(problems, "; "))
	}
	return removed, nil
}

// zoneOf returns the zone a hostname is in: the longest zone name it ends
// with.
func zoneOf(zones []cloudflare.Zone, hostname string) *cloudflare.Zone {
	var best *cloudflare.Zone
	for i, zone := range zones {
		if strings.HasSuffix(hostname, "."+strings.ToLower(zone.Name)) && (best == nil || len(zone.Name) > len(best.Name)) {
			best = &zones[i]
		}
	}
	return best
}
