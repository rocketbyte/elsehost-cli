// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"time"
)

// A quick link's hostname takes a few seconds to appear in DNS. Opening it
// sooner makes resolvers remember that it doesn't exist, for minutes, so
// quick links are only reported once they resolve. They're looked up with
// Cloudflare's DNS-over-HTTPS resolver: it learns new hostnames first, and
// asking it leaves the developer's own resolver (and its cache) alone. The
// hostname is Cloudflare's own, so nothing new is disclosed.

// dohEndpoint is the DNS-over-HTTPS JSON API.
var dohEndpoint = "https://cloudflare-dns.com/dns-query"

// dnsTimeout bounds the wait for a hostname to resolve.
var dnsTimeout = 30 * time.Second

// Resolves reports whether a hostname has an address in public DNS.
func Resolves(ctx context.Context, hostname string) (bool, error) {
	query := url.Values{"name": {hostname}, "type": {"A"}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, dohEndpoint+"?"+query.Encode(), nil)
	if err != nil {
		return false, err
	}
	request.Header.Set("Accept", "application/dns-json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return false, err
	}
	defer response.Body.Close()
	var reply struct {
		Status int `json:"Status"`
		Answer []struct {
			Type int `json:"type"`
		} `json:"Answer"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64*1024)).Decode(&reply); err != nil {
		return false, err
	}
	for _, answer := range reply.Answer {
		if answer.Type == 1 || answer.Type == 28 {
			return reply.Status == 0, nil
		}
	}
	return false, nil
}

// WaitForDNS waits until a hostname resolves in public DNS, for up to
// dnsTimeout, and reports whether it does. Lookup failures (such as no
// internet access from this computer) end the wait early: the link may
// still work for others.
func WaitForDNS(ctx context.Context, hostname string) bool {
	ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	for {
		resolved, err := Resolves(ctx, hostname)
		if resolved {
			return true
		}
		if err != nil && ctx.Err() == nil {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
}
