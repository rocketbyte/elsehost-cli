// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"bufio"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Metrics summarizes a connector's Prometheus metrics.
type Metrics struct {
	// Requests is the number of requests proxied to the app.
	Requests uint64 `json:"requests"`
	// Errors is the number of requests that failed to reach the app.
	Errors uint64 `json:"errors"`
	// InFlight is the number of requests being served now.
	InFlight uint64 `json:"inFlight"`
	// Responses counts responses by HTTP status code, such as "200".
	Responses map[string]uint64 `json:"responses"`
	// Connections is the number of connections to Cloudflare's edge; a
	// healthy connector keeps four.
	Connections uint64 `json:"connections"`
	// Locations are the edge locations it's connected to, such as "ord08".
	Locations []string `json:"locations"`
	// UptimeSeconds is how long the connector has been running.
	UptimeSeconds uint64 `json:"uptimeSeconds"`
}

// ParseMetrics reads the Prometheus text format that cloudflared serves at
// /metrics, keeping the series Offload reports. Lines it doesn't know are
// ignored, so newer connectors with more metrics still parse.
func ParseMetrics(text string, now time.Time) *Metrics {
	metrics := &Metrics{Responses: map[string]uint64{}, Locations: []string{}}
	locations := map[string]bool{}
	scanner := bufio.NewScanner(strings.NewReader(text))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, labels, value, ok := parseSample(line)
		if !ok {
			continue
		}
		count := uint64(math.Max(0, value))
		switch name {
		case "cloudflared_tunnel_total_requests":
			metrics.Requests += count
		case "cloudflared_tunnel_request_errors":
			metrics.Errors += count
		case "cloudflared_tunnel_concurrent_requests_per_tunnel":
			metrics.InFlight += count
		case "cloudflared_tunnel_response_by_code":
			if code := labels["status_code"]; code != "" {
				metrics.Responses[code] += count
			}
		case "cloudflared_tunnel_ha_connections":
			metrics.Connections += count
		case "cloudflared_tunnel_server_locations":
			if location := labels["edge_location"]; location != "" && value > 0 {
				locations[location] = true
			}
		case "process_start_time_seconds":
			if started := time.Unix(int64(value), 0); value > 0 && now.After(started) {
				metrics.UptimeSeconds = uint64(now.Sub(started).Seconds())
			}
		}
	}
	for location := range locations {
		metrics.Locations = append(metrics.Locations, location)
	}
	sort.Strings(metrics.Locations)
	return metrics
}

// parseSample parses a sample line: name{label="value",…} value [timestamp].
func parseSample(line string) (string, map[string]string, float64, bool) {
	labels := map[string]string{}
	name, rest := line, ""
	if open := strings.IndexByte(line, '{'); open >= 0 {
		close := strings.LastIndexByte(line, '}')
		if close < open {
			return "", nil, 0, false
		}
		name, rest = line[:open], line[close+1:]
		parseLabels(line[open+1:close], labels)
	} else if space := strings.IndexByte(line, ' '); space >= 0 {
		name, rest = line[:space], line[space:]
	} else {
		return "", nil, 0, false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", nil, 0, false
	}
	value, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return "", nil, 0, false
	}
	return name, labels, value, true
}

// parseLabels parses label pairs (key="value",…), with escaped quotes and
// backslashes in values.
func parseLabels(text string, labels map[string]string) {
	for len(text) > 0 {
		equals := strings.IndexByte(text, '=')
		if equals < 0 || equals+1 >= len(text) || text[equals+1] != '"' {
			return
		}
		key := strings.TrimSpace(strings.TrimLeft(text[:equals], ","))
		var value strings.Builder
		i := equals + 2
		for ; i < len(text) && text[i] != '"'; i++ {
			if text[i] == '\\' && i+1 < len(text) {
				i++
				if text[i] == 'n' {
					value.WriteByte('\n')
					continue
				}
			}
			value.WriteByte(text[i])
		}
		labels[key] = value.String()
		if i+1 >= len(text) {
			return
		}
		text = text[i+1:]
	}
}
