// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"context"
	"strings"
	"testing"
)

func TestProxyConfiguration(t *testing.T) {
	config := proxyConfiguration(Target{Service: "web", Port: 5173, LocalPort: 3000})
	for _, want := range []string{
		"set $app http://web:5173;",
		"proxy_pass $app;",
		// The app sees what it sees on this computer.
		"proxy_set_header Host localhost:3000;",
		"set $local http://localhost:3000;",
		`if ($http_origin = "https://$host") { set $origin $local; }`,
		"proxy_set_header Origin $origin;",
		"proxy_set_header Referer $referer;",
		`proxy_set_header X-Forwarded-Host "";`,
		// WebSockets, streaming, and any request.
		"proxy_set_header Upgrade $http_upgrade;",
		"proxy_set_header Connection $connection_upgrade;",
		"proxy_buffering off;",
		"client_max_body_size 0;",
		"underscores_in_headers on;",
		// Replies work at the public address.
		`proxy_redirect ~^https?://(?:localhost|127\.0\.0\.1)(?::3000)?(/.*)?$ https://$host$1;`,
		"proxy_cookie_domain localhost $host;",
		// Docker's DNS, so that the app's container can be recreated.
		"resolver 127.0.0.11",
		"server_tokens off;",
	} {
		if !strings.Contains(config, want) {
			t.Errorf("configuration lacks %q:\n%s", want, config)
		}
	}
	if strings.Contains(config, "'") {
		t.Error("the configuration has a single quote, which the script would have to escape")
	}
	if config := proxyConfiguration(Target{Service: "web", Port: 80}); !strings.Contains(config, "proxy_set_header Host localhost;") {
		t.Errorf("without a local port:\n%s", config)
	}
}

func TestProxyName(t *testing.T) {
	if name, _ := ProxyName("shop", "web", 5173); name != "offload-proxy-shop-web-5173" {
		t.Errorf("name %q", name)
	}
	long := strings.Repeat("a", 40)
	name, err := ProxyName(long, "web", 5173)
	if err != nil || len(name) > 63 || !strings.HasPrefix(name, proxyPrefix) {
		t.Errorf("long name %q, %v", name, err)
	}
	if other, _ := ProxyName(long, "api", 5173); other == name {
		t.Error("two ports have the same proxy")
	}
	if _, err := ProxyName("shop", "Web; rm -rf /", 1); err == nil {
		t.Error("an unsafe service was accepted")
	}
}

func TestRemoveProxiesScript(t *testing.T) {
	script, err := RemoveProxiesScript("shop", []string{"offload-proxy-shop-web-5173"})
	if err != nil {
		t.Fatal(err)
	}
	// Only the project's proxies are removed.
	if !strings.Contains(script, "= 'proxy/shop' ]; then docker rm -f offload-proxy-shop-web-5173") {
		t.Errorf("script:\n%s", script)
	}
	for _, name := range []string{"offload-share-shop-web-5173", "postgres", "offload-proxy-x;reboot"} {
		if _, err := RemoveProxiesScript("shop", []string{name}); err == nil {
			t.Errorf("%q would be removed", name)
		}
	}
}

func TestListSeparatesProxies(t *testing.T) {
	listed := parseListing(`@@share {"name":"offload-proxy-shop-web-5173","state":"running","service":"web","port":"5173","localPort":"3000","role":"proxy"}
@@share {"name":"offload-tunnel-shop","state":"running","mode":"domain","tunnel":"t","managed":"1"}
@@running web
`)
	if len(listed.shares) != 1 || listed.shares[0].Connector != "offload-tunnel-shop" {
		t.Fatalf("shares: %+v", listed.shares)
	}
	target := listed.proxies["offload-proxy-shop-web-5173"]
	if target.Service != "web" || target.Port != 5173 || target.LocalPort != 3000 {
		t.Errorf("proxies: %+v", listed.proxies)
	}
	shares := routeShares(listed.shares[0], []Route{
		{Hostname: "web.example.com", Service: "http://offload-proxy-shop-web-5173:8080"},
		{Hostname: "api.example.com", Service: "http://api:8000"},
	}, func(string) bool { return true }, listed.proxies)
	if len(shares) != 2 || shares[0].Service != "web" || shares[0].Port != 5173 || shares[0].LocalPort != 3000 || shares[1].Service != "api" {
		t.Errorf("routes: %+v %+v", shares[0], shares[1])
	}

	// A route stays at Cloudflare when its proxy is gone.
	shares = routeShares(listed.shares[0], []Route{{Hostname: "api.example.com", Service: "http://offload-proxy-shop-api-8000:8080"}},
		func(service string) bool { return service == "api" }, listed.proxies)
	if len(shares) != 1 || shares[0].State != StateAppStopped || !strings.Contains(shares[0].Detail, "Share the app again") {
		t.Errorf("route without its proxy: %+v", shares[0])
	}
}

// pruneHost lists a quick link, two proxies, and possibly a project
// connector whose routes can't be read; it records removals.
type pruneHost struct {
	*fakeConnector
	connector string
	removed   []string
}

func (p *pruneHost) Run(ctx context.Context, script string) (string, error) {
	if strings.Contains(script, "@@share") {
		return `@@share {"name":"offload-share-shop-web-5173","state":"running","service":"web","port":"5173","mode":"quick"}
@@share {"name":"offload-proxy-shop-web-5173","state":"running","service":"web","port":"5173","role":"proxy"}
@@share {"name":"offload-proxy-shop-api-8000","state":"running","service":"api","port":"8000","role":"proxy"}
` + p.connector + "@@running web\n@@running api\n", nil
	}
	if strings.Contains(script, "docker rm -f offload-proxy-") {
		p.removed = append(p.removed, script)
		return "", nil
	}
	return p.fakeConnector.Run(ctx, script)
}

func TestPruneProxies(t *testing.T) {
	host := &pruneHost{fakeConnector: &fakeConnector{}}
	PruneProxies(context.Background(), host, "shop", nil)
	if len(host.removed) != 1 || !strings.Contains(host.removed[0], "offload-proxy-shop-api-8000") || strings.Contains(host.removed[0], "offload-proxy-shop-web-5173") {
		t.Errorf("removed: %v", host.removed)
	}

	// When a project connector's routes are unknown, nothing is removed.
	host = &pruneHost{fakeConnector: &fakeConnector{}, connector: `@@share {"name":"offload-tunnel-shop","state":"exited","status":"Exited (1)","mode":"domain","tunnel":"t","managed":"1"}` + "\n"}
	PruneProxies(context.Background(), host, "shop", nil)
	if len(host.removed) != 0 {
		t.Errorf("removed with unknown routes: %v", host.removed)
	}
}
