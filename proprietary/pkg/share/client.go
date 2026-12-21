// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Dialer opens a byte stream to an address as the server sees it (see
// remote.Dial).
type Dialer func(ctx context.Context, address string) (io.ReadWriteCloser, error)

// Client reads a connector's metrics server, which is only reachable from its
// host, through a Dialer.
type Client struct {
	// Dial opens streams to the metrics server.
	Dial Dialer
	// Address is the metrics server's host address.
	Address string
}

// maxResponse bounds what's read from a metrics server.
const maxResponse = 4 << 20

// get fetches a path with one HTTP/1.0 request per stream, so that a stream
// that's a process (such as "ssh -W") ends with the response.
func (c *Client) get(ctx context.Context, path string) (int, []byte, error) {
	if c.Address == "" {
		return 0, nil, errors.New("the connector's metrics server isn't published")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	stream, err := c.Dial(ctx, c.Address)
	if err != nil {
		return 0, nil, err
	}
	defer stream.Close()
	// Closing the stream unblocks reads when the context ends.
	stop := context.AfterFunc(ctx, func() { stream.Close() })
	defer stop()

	if _, err := fmt.Fprintf(stream, "GET %s HTTP/1.0\r\nHost: localhost\r\nUser-Agent: offload\r\nConnection: close\r\n\r\n", path); err != nil {
		return 0, nil, err
	}
	response, err := http.ReadResponse(bufio.NewReader(stream), nil)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, fmt.Errorf("the connector didn't answer: %w", ctx.Err())
		}
		return 0, nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponse))
	if err != nil {
		return 0, nil, err
	}
	return response.StatusCode, body, nil
}

// Ready indicates whether the connector has a connection to Cloudflare's
// edge.
func (c *Client) Ready(ctx context.Context) (bool, error) {
	status, _, err := c.get(ctx, "/ready")
	if err != nil {
		return false, err
	}
	return status == http.StatusOK, nil
}

// QuickHostname returns a quick link's hostname, or "" until it has one.
func (c *Client) QuickHostname(ctx context.Context) (string, error) {
	status, body, err := c.get(ctx, "/quicktunnel")
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("the connector answered %d", status)
	}
	var reply struct {
		Hostname string `json:"hostname"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return "", fmt.Errorf("unexpected answer from the connector: %w", err)
	}
	hostname := strings.TrimSpace(reply.Hostname)
	if hostname != "" && !quickURLPattern.MatchString("https://"+hostname) {
		return "", fmt.Errorf("unexpected quick link hostname %q", hostname)
	}
	return hostname, nil
}

// Route is a public hostname of a tunnel and the origin it serves.
type Route struct {
	Hostname string `json:"hostname"`
	Service  string `json:"service"`
}

// Routes returns a remotely-managed tunnel's public hostnames, from the
// configuration Cloudflare sent the connector. It's empty until the
// connector received it.
func (c *Client) Routes(ctx context.Context) ([]Route, error) {
	status, body, err := c.get(ctx, "/config")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("the connector answered %d", status)
	}
	return parseRoutes(body)
}

// parseRoutes reads the connector's /config answer:
// {"version":3,"config":{"ingress":[{"hostname":…,"service":…},…],…}}.
func parseRoutes(body []byte) ([]Route, error) {
	var reply struct {
		Config struct {
			Ingress []Route `json:"ingress"`
		} `json:"config"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return nil, fmt.Errorf("unexpected tunnel configuration: %w", err)
	}
	var routes []Route
	for _, route := range reply.Config.Ingress {
		// The last rule is a catch-all without a hostname.
		if route.Hostname != "" {
			routes = append(routes, route)
		}
	}
	return routes, nil
}

// HostnamesFor returns the hostnames that route to origin. Origins are
// compared without a trailing slash, and "localhost" isn't an alias: the
// connector reaches the app by its service name.
func HostnamesFor(routes []Route, origin string) []string {
	var hostnames []string
	for _, route := range routes {
		if strings.TrimRight(strings.ToLower(route.Service), "/") == strings.ToLower(origin) && !strings.Contains(route.Hostname, "*") {
			hostnames = append(hostnames, route.Hostname)
		}
	}
	return hostnames
}

// Metrics returns the connector's metrics.
func (c *Client) Metrics(ctx context.Context) (*Metrics, error) {
	status, body, err := c.get(ctx, "/metrics")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("the connector answered %d", status)
	}
	return ParseMetrics(string(body), time.Now()), nil
}
