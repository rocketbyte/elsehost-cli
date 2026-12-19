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
		Service: "web", Port: 5173, LocalPort: 3000, Mode: ModeQuick}
}

func domainSpec(t *testing.T) *Spec {
	token, err := ParseToken(testToken)
	if err != nil {
		t.Fatal(err)
	}
	spec := quickSpec()
	spec.Mode, spec.Token = ModeDomain, token
	return spec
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
		"'--no-autoupdate'", "'--url' 'http://web:5173'", "'--http-host-header' 'localhost:3000'",
		"--label 'dev.offload.project=shop'", "--label 'dev.offload.local-port=3000'",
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
}

func TestStartScriptKeepsHost(t *testing.T) {
	spec := quickSpec()
	spec.KeepHost = true
	script, _ := StartScript(spec)
	if strings.Contains(script, "--http-host-header") {
		t.Error("the Host header is rewritten despite KeepHost")
	}
}

func TestStartScriptToken(t *testing.T) {
	script, err := StartScript(domainSpec(t))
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
		"umask 077", `-v "$HOME"/'.offload-credentials/shop/shares/offload-share-shop-web-5173.token':/run/offload/token:ro`,
		"'run' '--token-file' '/run/offload/token'",
		"--label 'dev.offload.tunnel=6ff42ae2-765d-4adf-8112-31c55c1551ef'",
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
	script, _ := StartScript(domainSpec(t))
	if output, err := exec.Command(sh, "-n", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("the script doesn't parse: %v\n%s", err, output)
	}
}

func TestSpecValidation(t *testing.T) {
	for name, change := range map[string]func(*Spec){
		"service":   func(s *Spec) { s.Service = "web; rm -rf /" },
		"project":   func(s *Spec) { s.Project = "Shop!" },
		"directory": func(s *Spec) { s.Directory = "~/offload/$(id)" },
		"compose":   func(s *Spec) { s.ComposeFile = "../compose.yaml" },
		"port":      func(s *Spec) { s.Port = 0 },
		"mode":      func(s *Spec) { s.Mode = "public" },
		"token":     func(s *Spec) { s.Mode = ModeDomain },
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
@@share {"name":"offload-share-shop-api-8000","state":"running","status":"Up 1 minute","created":"2026-12-19 10:05:00 +0000 UTC","ports":"127.0.0.1:55013->20241/tcp","service":"api","port":"8000","localPort":"8000","mode":"domain","tunnel":"6ff42ae2-765d-4adf-8112-31c55c1551ef"}
@@share {"name":"offload-share-shop-admin-80","state":"restarting","status":"Restarting (1) 3 seconds ago","created":"2026-12-19 10:05:00 +0000 UTC","ports":"","service":"admin","port":"80","localPort":"8080","mode":"quick","tunnel":""}
@@running web
@@url offload-share-shop-web-5173 https://old-name.trycloudflare.com
@@url offload-share-shop-web-5173 https://bright-river-1234.trycloudflare.com
@@url offload-share-shop-api-8000 https://evil.example.com
`

func TestParseList(t *testing.T) {
	shares := ParseList(listOutput)
	if len(shares) != 3 {
		t.Fatalf("got %d shares", len(shares))
	}
	web, api, admin := shares[0], shares[1], shares[2]
	if web.Name != "offload-share-shop-web-5173" || web.State != StateLive || web.URLs[0] != "https://bright-river-1234.trycloudflare.com" {
		t.Errorf("web: %+v", web)
	}
	if web.MetricsAddress != "127.0.0.1:55012" || web.LocalPort != 3000 || web.StartedAt.IsZero() {
		t.Errorf("web: %+v", web)
	}
	if api.State != StateAppStopped || len(api.URLs) != 0 || api.TunnelID == "" {
		t.Errorf("api: %+v", api)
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
		if strings.Contains(script, "docker rm -f offload-share-") {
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
	_, err := Start(context.Background(), host, domainSpec(t))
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
		config: `{"config":{"ingress":[{"hostname":"demo.example.com","service":"http://web:5173"},{"service":"http_status:404"}]}}`}
	result, err := Start(context.Background(), host, domainSpec(t))
	if err != nil {
		t.Fatal(err)
	}
	if result.Share.URLs[0] != "https://demo.example.com" || result.Share.TunnelID == "" {
		t.Errorf("unexpected %+v", result.Share)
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
	_, err := Start(context.Background(), host, domainSpec(t))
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
