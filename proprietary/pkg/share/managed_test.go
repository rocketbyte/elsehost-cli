// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/cloudflare"
)

const testAccount = "0123456789abcdef0123456789abcdef"

// fakeAPI is an in-memory Cloudflare account with one zone, example.com.
type fakeAPI struct {
	mutex   sync.Mutex
	tunnels map[string]*cloudflare.Tunnel
	configs map[string]*cloudflare.TunnelConfiguration
	records []cloudflare.Record
	deleted []string
	writes  int
	next    int
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{tunnels: map[string]*cloudflare.Tunnel{}, configs: map[string]*cloudflare.TunnelConfiguration{}}
}

var exampleZone = cloudflare.Zone{ID: "zone1", Name: "example.com", Status: "active", Account: cloudflare.Account{ID: testAccount}}

func (f *fakeAPI) Zones(context.Context) ([]cloudflare.Zone, error) {
	return []cloudflare.Zone{exampleZone}, nil
}

func (f *fakeAPI) FindZone(_ context.Context, name string) (*cloudflare.Zone, error) {
	if name != "example.com" {
		return nil, fmt.Errorf("the Cloudflare API token can't use the domain %s", name)
	}
	zone := exampleZone
	return &zone, nil
}

func (f *fakeAPI) FindTunnel(_ context.Context, _, name string) (*cloudflare.Tunnel, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	for _, tunnel := range f.tunnels {
		if tunnel.Name == name {
			copied := *tunnel
			return &copied, nil
		}
	}
	return nil, nil
}

func (f *fakeAPI) CreateTunnel(_ context.Context, _, name string) (*cloudflare.Tunnel, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	id := "6ff42ae2-765d-4adf-8112-31c55c1551ef"
	f.tunnels[id] = &cloudflare.Tunnel{ID: id, Name: name, ConfigSrc: "cloudflare"}
	f.configs[id] = &cloudflare.TunnelConfiguration{Other: map[string]json.RawMessage{}}
	return f.tunnels[id], nil
}

func (f *fakeAPI) TunnelToken(context.Context, string, string) (string, error) {
	return testToken, nil
}

func (f *fakeAPI) DeleteTunnel(_ context.Context, _, tunnel string) error {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	delete(f.tunnels, tunnel)
	f.deleted = append(f.deleted, tunnel)
	return nil
}

func (f *fakeAPI) Configuration(_ context.Context, _, tunnel string) (*cloudflare.TunnelConfiguration, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	config := f.configs[tunnel]
	copied := &cloudflare.TunnelConfiguration{Ingress: append([]cloudflare.IngressRule(nil), config.Ingress...), Other: config.Other}
	return copied, nil
}

func (f *fakeAPI) SetConfiguration(_ context.Context, _, tunnel string, configuration *cloudflare.TunnelConfiguration) error {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.writes++
	f.configs[tunnel] = configuration
	return nil
}

func (f *fakeAPI) Records(_ context.Context, _, name string) ([]cloudflare.Record, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	var found []cloudflare.Record
	for _, record := range f.records {
		if record.Name == name {
			found = append(found, record)
		}
	}
	return found, nil
}

func (f *fakeAPI) CreateTunnelRecord(_ context.Context, _, name, tunnel, comment string) (*cloudflare.Record, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.next++
	record := cloudflare.Record{ID: fmt.Sprintf("r%d", f.next), Type: "CNAME", Name: name, Content: cloudflare.TunnelTarget(tunnel), Proxied: true, Comment: comment}
	f.records = append(f.records, record)
	return &record, nil
}

func (f *fakeAPI) PointRecord(_ context.Context, _, id, tunnel, comment string) error {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	for i := range f.records {
		if f.records[i].ID == id {
			f.records[i].Content, f.records[i].Comment = cloudflare.TunnelTarget(tunnel), comment
		}
	}
	return nil
}

func (f *fakeAPI) DeleteRecord(_ context.Context, _, id string) error {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	var kept []cloudflare.Record
	for _, record := range f.records {
		if record.ID != id {
			kept = append(kept, record)
		}
	}
	f.records = kept
	return nil
}

// routesJSON returns a tunnel's configuration as its connector serves it.
func (f *fakeAPI) routesJSON() string {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	for _, config := range f.configs {
		data, _ := json.Marshal(map[string]any{"config": map[string]any{"ingress": config.Ingress}})
		return string(data)
	}
	return `{"config":{"ingress":[]}}`
}

// domainHost is a host whose connector serves the fake API's routes, and
// that remembers whether the project's connector runs.
type domainHost struct {
	*fakeConnector
	api     *fakeAPI
	running bool
	managed string
	// proxies are the proxies that run, as "service port".
	proxies map[string]bool
}

func newDomainHost(api *fakeAPI) *domainHost {
	return &domainHost{fakeConnector: &fakeConnector{ready: true, startOut: "@@started abc\n@@metrics 127.0.0.1:5000\n"}, api: api, managed: "1", proxies: map[string]bool{}}
}

func (d *domainHost) Run(ctx context.Context, script string) (string, error) {
	d.mutex.Lock()
	d.config = d.api.routesJSON()
	d.mutex.Unlock()
	switch {
	case strings.Contains(script, "echo \"@@proxy"):
		var output strings.Builder
		for _, match := range proxyEcho.FindAllStringSubmatch(script, -1) {
			d.proxies[match[1]+" "+match[2]] = true
			fmt.Fprintf(&output, "@@proxy %s %s\n", match[1], match[2])
		}
		return output.String(), nil
	case strings.Contains(script, "docker rm -f offload-proxy-"):
		for target := range d.proxies {
			service, port, _ := strings.Cut(target, " ")
			if strings.Contains(script, "offload-proxy-shop-"+service+"-"+port+" ") {
				delete(d.proxies, target)
			}
		}
		return "", nil
	case strings.Contains(script, "@@share"):
		var proxies strings.Builder
		for target := range d.proxies {
			service, port, _ := strings.Cut(target, " ")
			fmt.Fprintf(&proxies, `@@share {"name":"offload-proxy-shop-%s-%s","state":"running","status":"Up","service":%q,"port":%q,"localPort":"3000","role":"proxy"}`+"\n", service, port, service, port)
		}
		if !d.running {
			return proxies.String() + "@@running web\n@@running api\n", nil
		}
		tunnel := ""
		for id := range d.api.tunnels {
			tunnel = id
		}
		return proxies.String() + fmt.Sprintf(`@@share {"name":"offload-tunnel-shop","state":"running","status":"Up","created":"","ports":"127.0.0.1:5000->20241/tcp","service":"","port":"","localPort":"","mode":"domain","tunnel":%q,"managed":%q,"account":%q}`+"\n@@running web\n@@running api\n", tunnel, d.managed, testAccount), nil
	case strings.Contains(script, "docker run"):
		d.running = true
	case strings.Contains(script, "docker rm -f offload-tunnel-shop"):
		d.running = false
	}
	return d.fakeConnector.Run(ctx, script)
}

func domainRequest(routes ...RouteRequest) *DomainRequest {
	return &DomainRequest{Project: "shop", Directory: "~/offload/shop", ComposeFile: ".offload/compose.yaml",
		HostIdentity: "dev@box", Domain: "example.com", Routes: routes}
}

func TestShareOnDomain(t *testing.T) {
	fastTiming(t)
	api := newFakeAPI()
	host := newDomainHost(api)
	result, err := ShareOnDomain(context.Background(), host, api, domainRequest(
		RouteRequest{Hostname: "web-shop", Service: "web", Port: 5173, LocalPort: 3000},
		RouteRequest{Hostname: "api-shop.example.com", Service: "api", Port: 8000, LocalPort: 8000, KeepHost: true},
	))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Shares) != 2 || len(result.Problems) != 0 {
		t.Fatalf("unexpected %+v", result)
	}
	if result.Shares[0].URLs[0] != "https://web-shop.example.com" || result.Shares[0].State != StateLive || !result.Shares[0].Managed {
		t.Errorf("web: %+v", result.Shares[0])
	}
	if api.writes != 1 {
		t.Errorf("the configuration was written %d times, not once", api.writes)
	}
	config := api.configs["6ff42ae2-765d-4adf-8112-31c55c1551ef"]
	// The app is reached through its proxy, unless its hostname is kept.
	if len(config.Ingress) != 3 || config.Ingress[2].Service != catchAll ||
		config.Ingress[0].Service != "http://offload-proxy-shop-web-5173:8080" || config.Ingress[0].OriginRequest != nil ||
		config.Ingress[1].Service != "http://api:8000" || config.Ingress[1].OriginRequest != nil {
		t.Errorf("rules: %+v", config.Ingress)
	}
	if !host.proxies["web 5173"] || host.proxies["api 8000"] {
		t.Errorf("proxies: %v", host.proxies)
	}
	shares, err := List(context.Background(), host, "shop")
	if err != nil || len(shares) != 2 {
		t.Fatalf("listed %d shares, %v", len(shares), err)
	}
	for _, share := range shares {
		if share.Hostname == "web-shop.example.com" && (share.Service != "web" || share.Port != 5173 || share.LocalPort != 3000) {
			t.Errorf("listed a route to a proxy as %+v", share)
		}
	}
	if len(api.records) != 2 || !api.records[0].Proxied || api.records[0].Content != "6ff42ae2-765d-4adf-8112-31c55c1551ef.cfargotunnel.com" || !strings.HasPrefix(api.records[0].Comment, "offload:") {
		t.Errorf("records: %+v", api.records)
	}
	for _, script := range host.scripts {
		if strings.Contains(script, "docker run") && !strings.Contains(script, "dev.offload.managed=1") {
			t.Error("the connector isn't labeled as managed")
		}
	}

	// Sharing again reuses the tunnel, the connector, and the records.
	if _, err := ShareOnDomain(context.Background(), host, api, domainRequest(RouteRequest{Hostname: "web-shop", Service: "web", Port: 5173, LocalPort: 3000})); err != nil {
		t.Fatal(err)
	}
	if len(api.tunnels) != 1 || len(api.records) != 2 || len(api.configs["6ff42ae2-765d-4adf-8112-31c55c1551ef"].Ingress) != 3 {
		t.Errorf("sharing again duplicated something: %d tunnels, %d records", len(api.tunnels), len(api.records))
	}

	// Stopping one keeps the other, and the tunnel.
	stopped, err := StopOnDomain(context.Background(), host, api, &DomainStop{Project: "shop", HostIdentity: "dev@box", Hostnames: []string{"api-shop.example.com"}})
	if err != nil || len(stopped) != 1 {
		t.Fatalf("stop one: %v, %v", stopped, err)
	}
	if len(api.records) != 1 || api.records[0].Name != "web-shop.example.com" || len(api.tunnels) != 1 || !host.running {
		t.Errorf("stopping one share removed too much: %+v", api.records)
	}

	// Stopping the last one removes the connector and the tunnel.
	if _, err := StopOnDomain(context.Background(), host, api, &DomainStop{Project: "shop", HostIdentity: "dev@box"}); err != nil {
		t.Fatal(err)
	}
	if len(api.records) != 0 || len(api.tunnels) != 0 || host.running {
		t.Errorf("stopping all left %d records, %d tunnels, running %v", len(api.records), len(api.tunnels), host.running)
	}
}

func TestShareOnDomainLeavesOtherRecordsAlone(t *testing.T) {
	fastTiming(t)
	api := newFakeAPI()
	api.records = []cloudflare.Record{{ID: "mine", Type: "A", Name: "www.example.com", Content: "192.0.2.1"}}
	host := newDomainHost(api)
	result, err := ShareOnDomain(context.Background(), host, api, domainRequest(
		RouteRequest{Hostname: "www", Service: "web", Port: 5173},
		RouteRequest{Hostname: "api", Service: "api", Port: 8000},
	))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Shares) != 1 || len(result.Problems) != 1 || !strings.Contains(result.Problems[0].Error, "didn't create") {
		t.Fatalf("unexpected %+v", result)
	}
	if api.records[0].Content != "192.0.2.1" || api.records[0].Type != "A" {
		t.Error("an existing record was changed")
	}
	for _, rule := range api.configs["6ff42ae2-765d-4adf-8112-31c55c1551ef"].Ingress {
		if rule.Hostname == "www.example.com" {
			t.Error("a hostname whose record isn't Offload's was routed")
		}
	}

	// With every hostname taken, nothing is left behind.
	api = newFakeAPI()
	api.records = []cloudflare.Record{{ID: "mine", Type: "CNAME", Name: "www.example.com", Content: "elsewhere.example.net", Comment: "offload:offload-other-12345678 (created by Offload)"}}
	result, err = ShareOnDomain(context.Background(), newDomainHost(api), api, domainRequest(RouteRequest{Hostname: "www", Service: "web", Port: 5173}))
	if err != nil || len(result.Shares) != 0 || len(api.tunnels) != 0 {
		t.Errorf("unexpected %+v, %v, %d tunnels", result, err, len(api.tunnels))
	}
}

func TestShareOnDomainRefusesAnotherTunnel(t *testing.T) {
	api := newFakeAPI()
	host := newDomainHost(api)
	host.running, host.managed = true, "0"
	_, err := ShareOnDomain(context.Background(), host, api, domainRequest(RouteRequest{Hostname: "web", Service: "web", Port: 5173}))
	if err == nil || !strings.Contains(err.Error(), "another Cloudflare tunnel") {
		t.Fatalf("unexpected error %v", err)
	}
	if len(api.tunnels) != 0 || len(api.records) != 0 {
		t.Error("Cloudflare was changed")
	}
}

func TestShareOnDomainRollsBack(t *testing.T) {
	fastTiming(t)
	api := newFakeAPI()
	host := newDomainHost(api)
	host.fakeConnector.startOut = "@@problem no-network\n"
	_, err := ShareOnDomain(context.Background(), host, api, domainRequest(RouteRequest{Hostname: "web", Service: "web", Port: 5173}))
	if err == nil {
		t.Fatal("no error")
	}
	if len(api.records) != 0 {
		t.Errorf("records were left behind: %+v", api.records)
	}
	for _, config := range api.configs {
		for _, rule := range config.Ingress {
			if rule.Hostname != "" {
				t.Errorf("a route was left behind: %+v", rule)
			}
		}
	}
}

func TestHostname(t *testing.T) {
	for text, want := range map[string]string{
		"api": "api.example.com", "API.Example.com": "api.example.com", "web-shop.example.com.": "web-shop.example.com",
	} {
		if got, err := Hostname(text, "example.com"); err != nil || got != want {
			t.Errorf("Hostname(%q) = %q, %v", text, got, err)
		}
	}
	for _, text := range []string{"a.b", "a.b.example.com", "api.other.com", "-api", "", "x_y", "*"} {
		if _, err := Hostname(text, "example.com"); err == nil {
			t.Errorf("Hostname(%q) was accepted", text)
		}
	}
	if Label("My App_2") != "my-app-2" || Label("--") != "" {
		t.Errorf("Label: %q", Label("My App_2"))
	}
	if TunnelName("shop", "dev@box") == TunnelName("shop", "dev@other") || !strings.HasPrefix(TunnelName("shop", "dev@box"), "offload-shop-") {
		t.Error("tunnel names don't tell hosts apart")
	}
}

func TestWithRule(t *testing.T) {
	rules := []cloudflare.IngressRule{
		{Hostname: "a.example.com", Service: "http://old:1"},
		{Hostname: "b.example.com", Service: "http://b:2"},
		{Service: catchAll},
	}
	rules = withRule(rules, cloudflare.IngressRule{Hostname: "A.example.com", Service: "http://new:1"})
	if len(rules) != 3 || rules[0].Hostname != "b.example.com" || rules[1].Service != "http://new:1" || rules[2].Service != catchAll {
		t.Errorf("rules: %+v", rules)
	}
}

// proxyEcho finds the proxies ProxiesScript reports.
var proxyEcho = regexp.MustCompile(`echo "@@proxy (\S+) (\d+)"`)

func TestShareOnDomainStopsUnusedProxies(t *testing.T) {
	fastTiming(t)
	api := newFakeAPI()
	host := newDomainHost(api)
	if _, err := ShareOnDomain(context.Background(), host, api, domainRequest(
		RouteRequest{Hostname: "web-shop", Service: "web", Port: 5173, LocalPort: 3000},
		RouteRequest{Hostname: "api-shop", Service: "api", Port: 8000, LocalPort: 8000},
	)); err != nil {
		t.Fatal(err)
	}
	if len(host.proxies) != 2 {
		t.Fatalf("proxies: %v", host.proxies)
	}
	if _, err := StopOnDomain(context.Background(), host, api, &DomainStop{Project: "shop", HostIdentity: "dev@box", Hostnames: []string{"api-shop.example.com"}}); err != nil {
		t.Fatal(err)
	}
	if !host.proxies["web 5173"] || host.proxies["api 8000"] {
		t.Errorf("after stopping api: %v", host.proxies)
	}
}

func TestShareOnDomainSkipsStoppedApps(t *testing.T) {
	api := newFakeAPI()
	host := &stoppedProxyHost{newDomainHost(api)}
	result, err := ShareOnDomain(context.Background(), host, api, domainRequest(RouteRequest{Hostname: "web", Service: "web", Port: 5173}))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Shares) != 0 || len(result.Problems) != 1 || !strings.Contains(result.Problems[0].Error, "isn't running") {
		t.Errorf("unexpected %+v", result)
	}
	if len(api.records) != 0 || len(api.tunnels) != 0 {
		t.Error("Cloudflare was changed for an app that doesn't run")
	}
}

// stoppedProxyHost is a host whose apps don't run.
type stoppedProxyHost struct{ *domainHost }

func (s *stoppedProxyHost) Run(ctx context.Context, script string) (string, error) {
	if strings.Contains(script, "echo \"@@proxy") {
		return "@@problem app-stopped web\n", nil
	}
	return s.domainHost.Run(ctx, script)
}
