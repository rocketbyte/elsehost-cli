// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

func quickSpec() *Spec {
	return &Spec{Project: "shop", Directory: "~/offload/shop", ComposeFile: ".offload/compose.yaml",
		Service: "web", Port: 5173, LocalPort: 3000}
}

func tunnelSpec(t *testing.T) *TunnelSpec {
	token, err := ParseToken(testToken)
	if err != nil {
		t.Fatal(err)
	}
	return &TunnelSpec{Project: "shop", Directory: "~/offload/shop", ComposeFile: ".offload/compose.yaml", Token: token}
}

func TestStartScriptHardening(t *testing.T) {
	script, err := StartScript(quickSpec())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		Image,
		"--read-only", "--cap-drop ALL", "--security-opt no-new-privileges:true",
		"--memory 128m", "--cpus 0.5", "--pids-limit 128", "--restart unless-stopped",
		"-p 127.0.0.1::20241", "--user \"$uid:$gid\"", "--network \"$network\"",
		"'--no-autoupdate'", "'--url' 'http://offload-proxy-shop-web-5173:8080'",
		"--label 'dev.offload.project=shop'", "--label 'dev.offload.local-port=3000'",
		// The app's proxy is hardened the same way.
		ProxyImage, "--label 'dev.offload.role=proxy'", "--tmpfs /tmp:rw,noexec,nosuid,size=16m", "--memory 64m", "--pids-limit 64",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("start script lacks %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "com.docker.compose.project=") {
		t.Error("connectors must not carry Compose's project label, or Compose removes them as orphans")
	}
	if strings.Contains(script, "-p 0.0.0.0") || strings.Contains(script, "-p ::20241") {
		t.Error("the metrics server is published beyond loopback")
	}
	if strings.Contains(script, "--http-host-header") {
		t.Error("the connector rewrites Host, which is the proxy's job")
	}
}

func TestStartScriptKeepsHost(t *testing.T) {
	spec := quickSpec()
	spec.KeepHost = true
	script, _ := StartScript(spec)
	if strings.Contains(script, "--http-host-header") || strings.Contains(script, ProxyImage) || !strings.Contains(script, "'--url' 'http://web:5173'") {
		t.Errorf("the request is changed despite KeepHost:\n%s", script)
	}
}

func TestStartTunnelScriptToken(t *testing.T) {
	script, err := StartTunnelScript(tunnelSpec(t))
	if err != nil {
		t.Fatal(err)
	}
	// The token is only in the here-document, never in a command.
	before, rest, found := strings.Cut(script, "<<'OFFLOAD_TOKEN_END'\n")
	if !found || strings.Contains(before, testToken) {
		t.Fatal("the token appears before its here-document")
	}
	document, after, found := strings.Cut(rest, "\nOFFLOAD_TOKEN_END\n")
	if !found || document != testToken || strings.Contains(after, testToken) {
		t.Fatalf("the token isn't confined to its here-document:\n%s", script)
	}
	for _, want := range []string{
		"umask 077", `-v "$HOME"/'.offload-credentials/shop/shares/offload-tunnel-shop.token':/run/offload/token:ro`,
		"'run' '--token-file' '/run/offload/token'", "name=offload-tunnel-shop",
		"--label 'dev.offload.tunnel=6ff42ae2-765d-4adf-8112-31c55c1551ef'", "--label 'dev.offload.managed=0'",
		"--read-only", "--cap-drop ALL", "-p 127.0.0.1::20241", `docker network connect "$network" "$name"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("start script lacks %q", want)
		}
	}
	if strings.Contains(script, "TUNNEL_TOKEN") || strings.Contains(script, "--token ") {
		t.Error("the token is passed in the environment or as an argument")
	}
}

func TestStartScriptRuns(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell")
	}
	quick, _ := StartScript(quickSpec())
	tunnel, _ := StartTunnelScript(tunnelSpec(t))
	for _, script := range []string{quick, tunnel} {
		if output, err := exec.Command(sh, "-n", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("the script doesn't parse: %v\n%s", err, output)
		}
	}
}

func TestTunnelSpecValidation(t *testing.T) {
	for name, change := range map[string]func(*TunnelSpec){
		"project": func(s *TunnelSpec) { s.Project = "Shop!" },
		"token":   func(s *TunnelSpec) { s.Token = nil },
		"account": func(s *TunnelSpec) { s.Managed, s.Account = true, "x; reboot" },
	} {
		spec := tunnelSpec(t)
		change(spec)
		if _, err := StartTunnelScript(spec); err == nil {
			t.Errorf("%s: an unsafe spec was accepted", name)
		}
	}
	spec := tunnelSpec(t)
	spec.Managed, spec.Account = true, "0123456789abcdef0123456789abcdef"
	script, err := StartTunnelScript(spec)
	if err != nil || !strings.Contains(script, "dev.offload.managed=1") || !strings.Contains(script, "dev.offload.account=0123456789abcdef0123456789abcdef") {
		t.Errorf("managed spec: %v", err)
	}
}

func TestSpecValidation(t *testing.T) {
	for name, change := range map[string]func(*Spec){
		"service":   func(s *Spec) { s.Service = "web; rm -rf /" },
		"project":   func(s *Spec) { s.Project = "Shop!" },
		"directory": func(s *Spec) { s.Directory = "~/offload/$(id)" },
		"compose":   func(s *Spec) { s.ComposeFile = "../compose.yaml" },
		"port":      func(s *Spec) { s.Port = 0 },
	} {
		spec := quickSpec()
		change(spec)
		if _, err := StartScript(spec); err == nil {
			t.Errorf("%s: an unsafe spec was accepted", name)
		}
	}
}

func TestParseStarted(t *testing.T) {
	started := ParseStarted("Unable to find image\n@@started abc123\n@@metrics 127.0.0.1:55012\n")
	if started.ID != "abc123" || started.Existing || started.MetricsAddress != "127.0.0.1:55012" {
		t.Errorf("unexpected %+v", started)
	}
	if started := ParseStarted("@@exists abc\n@@metrics [::1]:4000\n"); !started.Existing || started.MetricsAddress != "[::1]:4000" {
		t.Errorf("unexpected %+v", started)
	}
	if started := ParseStarted("@@metrics 0.0.0.0:4000\n"); started.MetricsAddress != "" {
		t.Error("a metrics address beyond loopback was accepted")
	}
	if started := ParseStarted("@@problem tunnel-in-use offload-share-shop-api-80\n"); started.Problem != ProblemTunnelInUse || started.Detail != "offload-share-shop-api-80" {
		t.Errorf("unexpected %+v", started)
	}
}

func TestStopScript(t *testing.T) {
	script, err := StopScript("shop", []string{"offload-share-shop-web-5173"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, "docker rm -f offload-share-shop-web-5173") || !strings.Contains(script, "offload-share-shop-web-5173.token") {
		t.Errorf("unexpected script:\n%s", script)
	}
	if _, err := StopScript("shop", []string{"offload-tunnel-shop"}); err != nil {
		t.Errorf("the project connector was refused: %v", err)
	}
	if _, err := StopScript("shop", []string{"offload-tunnel-other"}); err == nil {
		t.Error("another project's connector was accepted")
	}
	if _, err := StopScript("shop", []string{"offload-share-other-web-1"}); err == nil {
		t.Error("another project's share was accepted")
	}
	if _, err := StopScript("shop", []string{"offload-share-shop-x; reboot"}); err == nil {
		t.Error("an unsafe name was accepted")
	}
}

func TestCleanupCommand(t *testing.T) {
	command, err := CleanupCommand("shop")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(command, "$'") {
		t.Errorf("the command can't be embedded in a double-quoted argument: %s", command)
	}
	if !strings.Contains(command, "label=dev.offload.project=shop") || !strings.Contains(command, ".offload-credentials/shop/shares") {
		t.Errorf("unexpected command: %s", command)
	}
}

const listOutput = `@@share {"name":"offload-share-shop-web-5173","state":"running","status":"Up 2 minutes","created":"2026-12-19 10:04:05 +0000 UTC","ports":"127.0.0.1:55012->20241/tcp","service":"web","port":"5173","localPort":"3000","mode":"quick","tunnel":""}
@@share {"name":"offload-tunnel-shop","state":"running","status":"Up 1 minute","created":"2026-12-19 10:05:00 +0000 UTC","ports":"127.0.0.1:55013->20241/tcp","service":"","port":"","localPort":"","mode":"domain","tunnel":"6ff42ae2-765d-4adf-8112-31c55c1551ef","managed":"1","account":"0123456789abcdef0123456789abcdef"}
@@share {"name":"offload-share-shop-admin-80","state":"restarting","status":"Restarting (1) 3 seconds ago","created":"2026-12-19 10:05:00 +0000 UTC","ports":"","service":"admin","port":"80","localPort":"8080","mode":"quick","tunnel":""}
@@running web
@@url offload-share-shop-web-5173 https://old-name.trycloudflare.com
@@url offload-share-shop-web-5173 https://bright-river-1234.trycloudflare.com
@@url offload-tunnel-shop https://evil.example.com
`

func TestParseList(t *testing.T) {
	shares := ParseList(listOutput)
	if len(shares) != 3 {
		t.Fatalf("got %d shares", len(shares))
	}
	tunnel, web, admin := shares[0], shares[1], shares[2]
	if web.Name != "offload-share-shop-web-5173" || web.State != StateLive || web.URLs[0] != "https://bright-river-1234.trycloudflare.com" {
		t.Errorf("web: %+v", web)
	}
	if web.MetricsAddress != "127.0.0.1:55012" || web.LocalPort != 3000 || web.StartedAt.IsZero() {
		t.Errorf("web: %+v", web)
	}
	if tunnel.Connector != "offload-tunnel-shop" || len(tunnel.URLs) != 0 || tunnel.TunnelID == "" || !tunnel.Managed || tunnel.Account == "" {
		t.Errorf("tunnel: %+v", tunnel)
	}
	if admin.State != StateError {
		t.Errorf("admin: %+v", admin)
	}
}

func TestParseMetrics(t *testing.T) {
	text := `# HELP cloudflared_tunnel_total_requests Amount of requests proxied
# TYPE cloudflared_tunnel_total_requests counter
cloudflared_tunnel_total_requests 10
cloudflared_tunnel_request_errors 1
cloudflared_tunnel_concurrent_requests_per_tunnel 2
cloudflared_tunnel_response_by_code{status_code="200"} 8
cloudflared_tunnel_response_by_code{status_code="404"} 2
cloudflared_tunnel_ha_connections 4
cloudflared_tunnel_server_locations{connection_id="0",edge_location="ord08"} 1
cloudflared_tunnel_server_locations{connection_id="1",edge_location="mia01"} 1
cloudflared_tunnel_server_locations{connection_id="2",edge_location="ord08"} 1
cloudflared_tunnel_server_locations{connection_id="3",edge_location="old01"} 0
process_start_time_seconds 1.7976e+09
go_gc_duration_seconds{quantile="0.5"} NaN
garbage line
`
	metrics := ParseMetrics(text, time.Unix(1797600060, 0))
	if metrics.Requests != 10 || metrics.Errors != 1 || metrics.InFlight != 2 || metrics.Connections != 4 {
		t.Errorf("unexpected %+v", metrics)
	}
	if metrics.Responses["200"] != 8 || metrics.Responses["404"] != 2 {
		t.Errorf("responses %v", metrics.Responses)
	}
	if strings.Join(metrics.Locations, ",") != "mia01,ord08" {
		t.Errorf("locations %v", metrics.Locations)
	}
	if metrics.UptimeSeconds != 60 {
		t.Errorf("uptime %d", metrics.UptimeSeconds)
	}
}

func TestRouteShares(t *testing.T) {
	connector := &Share{Name: "offload-tunnel-shop", Connector: "offload-tunnel-shop", Mode: ModeDomain, State: StateLive, containerState: "running"}
	routes := []Route{
		{Hostname: "web-shop.example.com", Service: "http://web:5173"},
		{Hostname: "api-shop.example.com", Service: "http://api:8000/"},
		{Hostname: "*.example.com", Service: "http://web:5173"},
		{Hostname: "files.example.com", Service: "unix:/tmp/socket"},
	}
	shares := routeShares(connector, routes, func(service string) bool { return service == "web" }, nil)
	if len(shares) != 2 {
		t.Fatalf("got %+v", shares)
	}
	if shares[0].Name != "web-shop.example.com" || shares[0].State != StateLive || shares[0].URLs[0] != "https://web-shop.example.com" || shares[0].Port != 5173 {
		t.Errorf("web: %+v", shares[0])
	}
	if shares[1].Service != "api" || shares[1].State != StateAppStopped || shares[1].Connector != "offload-tunnel-shop" {
		t.Errorf("api: %+v", shares[1])
	}
	if empty := routeShares(connector, nil, nil, nil); len(empty) != 1 || empty[0].State != StateStarting {
		t.Errorf("a connector without routes: %+v", empty)
	}
}

func TestRoutes(t *testing.T) {
	routes, err := parseRoutes([]byte(`{"version":3,"config":{"ingress":[{"hostname":"api.example.com","service":"http://web:5173/"},{"hostname":"other.example.com","service":"http://api:8000"},{"hostname":"*.example.com","service":"http://web:5173"},{"service":"http_status:404"}],"warp-routing":{"enabled":false}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := HostnamesFor(routes, "http://web:5173"); len(got) != 1 || got[0] != "api.example.com" {
		t.Errorf("hostnames %v", got)
	}
}

// fakeConnector serves a connector's metrics server endpoints.
type fakeConnector struct {
	mutex     sync.Mutex
	ready     bool
	hostname  string
	config    string
	scripts   []string
	startOut  string
	dialError error
}

func (f *fakeConnector) Run(_ context.Context, script string) (string, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.scripts = append(f.scripts, script)
	switch {
	case strings.Contains(script, "docker run"):
		return f.startOut, nil
	case strings.Contains(script, "docker logs --tail 40"):
		return "2026-12-19T10:00:00Z ERR Failed to dial a quic connection error=\"timeout: no recent network activity\"\n", nil
	}
	return "", nil
}

func (f *fakeConnector) Dial(_ context.Context, _ string) (io.ReadWriteCloser, error) {
	if f.dialError != nil {
		return nil, f.dialError
	}
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		request, err := http.ReadRequest(bufio.NewReader(server))
		if err != nil {
			return
		}
		f.mutex.Lock()
		status, body := 200, ""
		switch request.URL.Path {
		case "/ready":
			if !f.ready {
				status = 503
			}
		case "/quicktunnel":
			body = fmt.Sprintf(`{"hostname":"%s"}`, f.hostname)
		case "/config":
			body = f.config
		}
		f.mutex.Unlock()
		fmt.Fprintf(server, "HTTP/1.0 %d X\r\nContent-Length: %d\r\n\r\n%s", status, len(body), body)
	}()
	return client, nil
}

func (f *fakeConnector) ranStop() bool {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	for _, script := range f.scripts {
		if strings.Contains(script, "docker rm -f offload-") {
			return true
		}
	}
	return false
}

func fastTiming(t *testing.T) {
	timeout, interval := startTimeout, pollInterval
	startTimeout, pollInterval = 600*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { startTimeout, pollInterval = timeout, interval })
}

func TestStartQuick(t *testing.T) {
	fastTiming(t)
	host := &fakeConnector{ready: true, hostname: "bright-river-1234.trycloudflare.com", startOut: "@@started abc\n@@metrics 127.0.0.1:5000\n"}
	result, err := Start(context.Background(), host, quickSpec())
	if err != nil {
		t.Fatal(err)
	}
	if result.Share.State != StateLive || result.Share.URLs[0] != "https://bright-river-1234.trycloudflare.com" {
		t.Errorf("unexpected %+v", result.Share)
	}
}

func TestStartRollsBack(t *testing.T) {
	fastTiming(t)
	host := &fakeConnector{ready: false, startOut: "@@started abc\n@@metrics 127.0.0.1:5000\n"}
	_, err := Start(context.Background(), host, quickSpec())
	if err == nil || !strings.Contains(err.Error(), "didn't connect") || !strings.Contains(err.Error(), "quic") {
		t.Fatalf("unexpected error %v", err)
	}
	if !host.ranStop() {
		t.Error("the connector wasn't removed")
	}
}

func TestStartDomainWithoutRoute(t *testing.T) {
	fastTiming(t)
	host := &fakeConnector{ready: true, startOut: "@@started abc\n@@metrics 127.0.0.1:5000\n",
		config: `{"config":{"ingress":[{"hostname":"api.example.com","service":"http://localhost:8080"},{"service":"http_status:404"}]}}`}
	_, err := StartWithTunnelToken(context.Background(), host, tunnelSpec(t), []string{"http://web:5173"})
	if err == nil || !strings.Contains(err.Error(), "http://web:5173") || !strings.Contains(err.Error(), "api.example.com") {
		t.Fatalf("unexpected error %v", err)
	}
	if !host.ranStop() {
		t.Error("the connector wasn't removed")
	}
	if strings.Contains(err.Error(), testToken) {
		t.Error("the error reveals the token")
	}
}

func TestStartDomain(t *testing.T) {
	fastTiming(t)
	host := &fakeConnector{ready: true, startOut: "@@started abc\n@@metrics 127.0.0.1:5000\n",
		config: `{"config":{"ingress":[{"hostname":"demo.example.com","service":"http://web:5173"},{"hostname":"api.example.com","service":"http://api:8000"},{"service":"http_status:404"}]}}`}
	result, err := StartWithTunnelToken(context.Background(), host, tunnelSpec(t), []string{"http://web:5173", "http://db:5432"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Shares) != 1 || result.Shares[0].URLs[0] != "https://demo.example.com" || result.Shares[0].TunnelID == "" || result.Shares[0].State != StateLive {
		t.Errorf("unexpected %+v", result.Shares)
	}
	if len(result.Missing) != 1 || result.Missing[0] != "http://db:5432" || len(result.Routes) != 2 {
		t.Errorf("unexpected %+v", result)
	}
	if host.ranStop() {
		t.Error("a working connector was removed")
	}
}

func TestStartReportsProblems(t *testing.T) {
	host := &fakeConnector{startOut: "@@problem app-stopped\n"}
	if _, err := Start(context.Background(), host, quickSpec()); err == nil || !strings.Contains(err.Error(), "offload start web") {
		t.Fatalf("unexpected error %v", err)
	}
}

func TestStartWithoutPortForwarding(t *testing.T) {
	fastTiming(t)
	host := &fakeConnector{dialError: errors.New("channel 0: open failed: administratively prohibited"),
		startOut: "@@started abc\n@@metrics 127.0.0.1:5000\n"}
	// The quick link is read from the connector's log instead.
	listing := &listingHost{fakeConnector: host}
	result, err := Start(context.Background(), listing, quickSpec())
	if err != nil {
		t.Fatal(err)
	}
	if result.Share.URLs[0] != "https://bright-river-1234.trycloudflare.com" {
		t.Errorf("unexpected %+v", result.Share)
	}
}

// listingHost answers list scripts with listOutput.
type listingHost struct{ *fakeConnector }

func (l *listingHost) Run(ctx context.Context, script string) (string, error) {
	if strings.Contains(script, "@@share") {
		return listOutput, nil
	}
	return l.fakeConnector.Run(ctx, script)
}

func TestStartFailsFastOnDeletedTunnel(t *testing.T) {
	timeout, interval := startTimeout, pollInterval
	startTimeout, pollInterval = 5*time.Second, 10*time.Millisecond
	t.Cleanup(func() { startTimeout, pollInterval = timeout, interval })
	host := &deletedTunnelHost{fakeConnector: &fakeConnector{ready: false, startOut: "@@started abc\n@@metrics 127.0.0.1:5000\n"}}
	began := time.Now()
	_, err := StartWithTunnelToken(context.Background(), host, tunnelSpec(t), []string{"http://web:5173"})
	if err == nil || !strings.Contains(err.Error(), "deleted") {
		t.Fatalf("unexpected error %v", err)
	}
	if time.Since(began) > 2*time.Second {
		t.Error("a permanent failure was waited out")
	}
	if !host.ranStop() {
		t.Error("the connector wasn't removed")
	}
}

// deletedTunnelHost's connector logs that its tunnel doesn't exist.
type deletedTunnelHost struct{ *fakeConnector }

func (d *deletedTunnelHost) Run(ctx context.Context, script string) (string, error) {
	if strings.Contains(script, "docker logs --tail 40") {
		return `2026-12-19T19:24:40Z ERR Register tunnel error from server side error="Failed to get tunnel" connIndex=0` + "\n", nil
	}
	return d.fakeConnector.Run(ctx, script)
}
