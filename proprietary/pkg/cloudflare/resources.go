// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package cloudflare

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Account is a Cloudflare account.
type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Zone is a domain in Cloudflare.
type Zone struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Status  string  `json:"status"`
	Account Account `json:"account"`
}

// Zones returns the active zones the token can read.
func (c *Client) Zones(ctx context.Context) ([]Zone, error) {
	var zones []Zone
	for page := 1; page <= 20; page++ {
		var batch []Zone
		query := url.Values{"status": {"active"}, "per_page": {"50"}, "page": {strconv.Itoa(page)}}
		response, err := c.call(ctx, http.MethodGet, "/zones", query, nil, &batch, PermissionZone)
		if err != nil {
			return nil, err
		}
		zones = append(zones, batch...)
		if response.ResultInfo == nil || page >= response.ResultInfo.TotalPages {
			break
		}
	}
	return zones, nil
}

// FindZone returns the active zone of a domain, such as "example.com".
func (c *Client) FindZone(ctx context.Context, name string) (*Zone, error) {
	var zones []Zone
	query := url.Values{"name": {strings.ToLower(name)}, "status": {"active"}}
	if _, err := c.call(ctx, http.MethodGet, "/zones", query, nil, &zones, PermissionZone); err != nil {
		return nil, err
	}
	for _, zone := range zones {
		if strings.EqualFold(zone.Name, name) {
			return &zone, nil
		}
	}
	return nil, fmt.Errorf("the Cloudflare API token can't use the domain %s: add it to the token's zones (with %s and %s), "+
		"or check that the domain is active in Cloudflare", name, PermissionDNS, PermissionZone)
}

// Tunnel is a Cloudflare Tunnel.
type Tunnel struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	ConfigSrc string `json:"config_src"`
}

// CanManageTunnels checks that the token can list an account's tunnels.
func (c *Client) CanManageTunnels(ctx context.Context, account string) error {
	var tunnels []Tunnel
	query := url.Values{"per_page": {"1"}, "is_deleted": {"false"}}
	_, err := c.call(ctx, http.MethodGet, "/accounts/"+segment(account)+"/cfd_tunnel", query, nil, &tunnels, PermissionTunnel)
	return err
}

// FindTunnel returns the account's tunnel with a name, or nil.
func (c *Client) FindTunnel(ctx context.Context, account, name string) (*Tunnel, error) {
	var tunnels []Tunnel
	query := url.Values{"name": {name}, "is_deleted": {"false"}}
	if _, err := c.call(ctx, http.MethodGet, "/accounts/"+segment(account)+"/cfd_tunnel", query, nil, &tunnels, PermissionTunnel); err != nil {
		return nil, err
	}
	for _, tunnel := range tunnels {
		if tunnel.Name == name {
			return &tunnel, nil
		}
	}
	return nil, nil
}

// CreateTunnel creates a remotely-managed tunnel (its configuration is kept
// by Cloudflare).
func (c *Client) CreateTunnel(ctx context.Context, account, name string) (*Tunnel, error) {
	var tunnel Tunnel
	body := map[string]string{"name": name, "config_src": "cloudflare"}
	if _, err := c.call(ctx, http.MethodPost, "/accounts/"+segment(account)+"/cfd_tunnel", nil, body, &tunnel, PermissionTunnel); err != nil {
		return nil, err
	}
	if tunnel.ID == "" {
		return nil, fmt.Errorf("cloudflare didn't return the new tunnel's id")
	}
	return &tunnel, nil
}

// TunnelToken returns the token that runs a tunnel. It's a secret.
func (c *Client) TunnelToken(ctx context.Context, account, tunnel string) (string, error) {
	var token string
	if _, err := c.call(ctx, http.MethodGet, "/accounts/"+segment(account)+"/cfd_tunnel/"+segment(tunnel)+"/token", nil, nil, &token, PermissionTunnel); err != nil {
		return "", err
	}
	if token == "" {
		return "", fmt.Errorf("cloudflare didn't return the tunnel's token")
	}
	return token, nil
}

// DeleteTunnel disconnects a tunnel's connectors and deletes it.
func (c *Client) DeleteTunnel(ctx context.Context, account, tunnel string) error {
	path := "/accounts/" + segment(account) + "/cfd_tunnel/" + segment(tunnel)
	if _, err := c.call(ctx, http.MethodDelete, path+"/connections", nil, nil, nil, PermissionTunnel); err != nil && !IsNotFound(err) {
		return err
	}
	if _, err := c.call(ctx, http.MethodDelete, path, nil, nil, nil, PermissionTunnel); err != nil && !IsNotFound(err) {
		return err
	}
	return nil
}

// IngressRule is one route of a tunnel. OriginRequest is kept as it is, so
// that rules Offload doesn't manage are written back unchanged.
type IngressRule struct {
	Hostname      string          `json:"hostname,omitempty"`
	Path          string          `json:"path,omitempty"`
	Service       string          `json:"service"`
	OriginRequest json.RawMessage `json:"originRequest,omitempty"`
}

// TunnelConfiguration is a remotely-managed tunnel's configuration. Other
// holds the rest of it (such as the default originRequest), which is written
// back unchanged.
type TunnelConfiguration struct {
	Ingress []IngressRule
	Other   map[string]json.RawMessage
}

// Configuration returns a tunnel's configuration.
func (c *Client) Configuration(ctx context.Context, account, tunnel string) (*TunnelConfiguration, error) {
	var result struct {
		Config map[string]json.RawMessage `json:"config"`
	}
	path := "/accounts/" + segment(account) + "/cfd_tunnel/" + segment(tunnel) + "/configurations"
	if _, err := c.call(ctx, http.MethodGet, path, nil, nil, &result, PermissionTunnel); err != nil {
		return nil, err
	}
	configuration := &TunnelConfiguration{Other: map[string]json.RawMessage{}}
	for key, value := range result.Config {
		if key == "ingress" {
			if err := json.Unmarshal(value, &configuration.Ingress); err != nil {
				return nil, fmt.Errorf("unexpected tunnel configuration from Cloudflare: %w", err)
			}
			continue
		}
		configuration.Other[key] = value
	}
	return configuration, nil
}

// SetConfiguration replaces a tunnel's configuration.
func (c *Client) SetConfiguration(ctx context.Context, account, tunnel string, configuration *TunnelConfiguration) error {
	config := map[string]any{}
	for key, value := range configuration.Other {
		config[key] = value
	}
	config["ingress"] = configuration.Ingress
	path := "/accounts/" + segment(account) + "/cfd_tunnel/" + segment(tunnel) + "/configurations"
	_, err := c.call(ctx, http.MethodPut, path, nil, map[string]any{"config": config}, nil, PermissionTunnel)
	return err
}

// Record is a DNS record.
type Record struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
	Comment string `json:"comment"`
}

// Records returns a zone's records with a name, of any type.
func (c *Client) Records(ctx context.Context, zone, name string) ([]Record, error) {
	var records []Record
	query := url.Values{"name": {strings.ToLower(name)}, "per_page": {"100"}}
	if _, err := c.call(ctx, http.MethodGet, "/zones/"+segment(zone)+"/dns_records", query, nil, &records, PermissionDNS); err != nil {
		return nil, err
	}
	return records, nil
}

// CreateTunnelRecord creates a proxied CNAME from a name to a tunnel.
func (c *Client) CreateTunnelRecord(ctx context.Context, zone, name, tunnel, comment string) (*Record, error) {
	var record Record
	body := map[string]any{"type": "CNAME", "name": strings.ToLower(name), "content": TunnelTarget(tunnel), "proxied": true, "ttl": 1, "comment": comment}
	if _, err := c.call(ctx, http.MethodPost, "/zones/"+segment(zone)+"/dns_records", nil, body, &record, PermissionDNS); err != nil {
		return nil, err
	}
	return &record, nil
}

// PointRecord points a CNAME at a tunnel.
func (c *Client) PointRecord(ctx context.Context, zone, record, tunnel, comment string) error {
	body := map[string]any{"content": TunnelTarget(tunnel), "proxied": true, "comment": comment}
	_, err := c.call(ctx, http.MethodPatch, "/zones/"+segment(zone)+"/dns_records/"+segment(record), nil, body, nil, PermissionDNS)
	return err
}

// DeleteRecord deletes a DNS record.
func (c *Client) DeleteRecord(ctx context.Context, zone, record string) error {
	_, err := c.call(ctx, http.MethodDelete, "/zones/"+segment(zone)+"/dns_records/"+segment(record), nil, nil, nil, PermissionDNS)
	if IsNotFound(err) {
		return nil
	}
	return err
}

// TunnelTarget is the name a tunnel's CNAME records point at.
func TunnelTarget(tunnel string) string {
	return tunnel + ".cfargotunnel.com"
}
