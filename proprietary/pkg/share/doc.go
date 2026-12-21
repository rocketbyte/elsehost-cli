// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package share makes a running project's ports reachable on the internet
// through Cloudflare Tunnel.
//
// Each share is a cloudflared container on the project's host, next to the
// project but outside its Compose project (so Compose never recreates or
// removes it). It joins the network of the app it shares and connects out to
// Cloudflare's edge, so the host opens no inbound port. Its labels are the
// only record of the share: listing reads the host's containers, never a
// file that could go stale.
//
// The package builds the scripts that start, list, and stop connectors, and
// parses what connectors report (their public hostname, tunnel
// configuration, and Prometheus metrics). Running scripts and reaching the
// connector's metrics port are left to the caller, which uses the remote
// package, so the package stays free of transport and CLI concerns.
package share
