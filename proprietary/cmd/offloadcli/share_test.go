// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"strings"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/share"
)

var testTargets = []shareTarget{
	{label: "web", service: "app", port: 5173, localPort: 3000},
	{label: "api", service: "app", port: 8000, localPort: 8000},
	{label: "db", service: "db", port: 5432, localPort: 5432},
}

func TestResolveTarget(t *testing.T) {
	for text, want := range map[string]uint16{
		"3000":     3000,
		"web":      3000,
		"api":      8000,
		"app:8000": 8000,
		"db":       5432,
	} {
		target, err := resolveTarget(testTargets, text)
		if err != nil {
			t.Errorf("%q: %v", text, err)
		} else if target.localPort != want {
			t.Errorf("%q: got localhost:%d, want %d", text, target.localPort, want)
		}
	}
}

func TestResolveTargetExplains(t *testing.T) {
	if _, err := resolveTarget(testTargets, "app"); err == nil || !strings.Contains(err.Error(), "several ports") {
		t.Errorf("ambiguous service: %v", err)
	}
	if _, err := resolveTarget(testTargets, "9999"); err == nil || !strings.Contains(err.Error(), "3000 (web)") {
		t.Errorf("unknown port: %v", err)
	}
	if _, err := resolveTarget(nil, "3000"); err == nil || !strings.Contains(err.Error(), "doesn't forward any ports") {
		t.Errorf("no ports: %v", err)
	}
}

func TestSelectShares(t *testing.T) {
	shares := []*share.Share{
		{Name: "offload-share-shop-app-5173", Service: "app", Port: 5173, LocalPort: 3000},
		{Name: "offload-share-shop-db-5432", Service: "db", Port: 5432, LocalPort: 5432},
	}
	for names, want := range map[string]string{
		"3000":                       "offload-share-shop-app-5173",
		"web":                        "offload-share-shop-app-5173",
		"app:5173":                   "offload-share-shop-app-5173",
		"offload-share-shop-db-5432": "offload-share-shop-db-5432",
		"db 3000":                    "offload-share-shop-db-5432 offload-share-shop-app-5173",
	} {
		chosen, err := selectShares(shares, testTargets, strings.Fields(names))
		if err != nil {
			t.Errorf("%q: %v", names, err)
			continue
		}
		var got []string
		for _, s := range chosen {
			got = append(got, s.Name)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: got %v, want %s", names, got, want)
		}
	}
	if _, err := selectShares(shares, testTargets, []string{"8000"}); err == nil {
		t.Error("a port that isn't shared was selected")
	}
}

func TestDefaultLabels(t *testing.T) {
	targets := []shareTarget{
		{label: "web", service: "web", port: 5173, published: 3000, localPort: 3000},
		{label: "api", service: "api", port: 8000, published: 18000, localPort: 8000},
		{label: "api", service: "api", port: 9000, published: 19000, localPort: 9000},
		{label: "Admin Panel", service: "admin", port: 80, published: 8080, localPort: 8080},
	}
	labels := defaultLabels(targets, "my_shop")
	for target, want := range map[shareTarget]string{
		targets[0]: "web-my-shop", targets[1]: "api-18000-my-shop", targets[2]: "api-19000-my-shop", targets[3]: "admin-panel-my-shop",
	} {
		if labels[target] != want {
			t.Errorf("%s: %q, want %q", target.label, labels[target], want)
		}
	}
}

func TestSelectDomainShares(t *testing.T) {
	targets := []shareTarget{{label: "web", service: "web", port: 5173, localPort: 3000}}
	shares := []*share.Share{
		{Name: "web-shop.example.com", Connector: "offload-tunnel-shop", Hostname: "web-shop.example.com", Service: "web", Port: 5173, LocalPort: 3000, Mode: share.ModeDomain},
		{Name: "offload-tunnel-shop", Connector: "offload-tunnel-shop", Mode: share.ModeDomain},
	}
	for _, name := range []string{"web-shop.example.com", "3000", "web"} {
		chosen, err := selectShares(shares, targets, []string{name})
		if err != nil || len(chosen) != 1 || chosen[0] != shares[0] {
			t.Errorf("%s: %v, %v", name, chosen, err)
		}
	}
	if chosen, _ := selectShares(shares, targets, []string{"offload-tunnel-shop"}); len(chosen) != 2 {
		t.Errorf("the connector's name selects its shares: %v", chosen)
	}
}
