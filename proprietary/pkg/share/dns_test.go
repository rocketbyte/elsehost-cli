// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestWaitForDNS(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("name") != "bright-river-1234.trycloudflare.com" || r.Header.Get("Accept") != "application/dns-json" {
			t.Errorf("unexpected query %s", r.URL)
		}
		if calls.Add(1) < 2 {
			w.Write([]byte(`{"Status":3}`))
			return
		}
		w.Write([]byte(`{"Status":0,"Answer":[{"name":"x","type":5},{"name":"x","type":1,"data":"104.16.230.132"}]}`))
	}))
	defer server.Close()
	endpoint, timeout := dohEndpoint, dnsTimeout
	dohEndpoint, dnsTimeout = server.URL, 5*time.Second
	t.Cleanup(func() { dohEndpoint, dnsTimeout = endpoint, timeout })

	if !WaitForDNS(context.Background(), "bright-river-1234.trycloudflare.com") {
		t.Fatal("the hostname didn't resolve")
	}
	if calls.Load() != 2 {
		t.Errorf("asked %d times", calls.Load())
	}
}
