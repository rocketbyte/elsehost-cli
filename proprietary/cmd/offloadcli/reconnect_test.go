// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"testing"

	"github.com/rocketbyte/offload-runtime/pkg/url"
)

// TestReaches matches sessions by the server they reach over SSH.
func TestReaches(t *testing.T) {
	ssh := &url.URL{Protocol: url.Protocol_SSH, User: "dev", Host: "devbox"}
	for _, test := range []struct {
		u      *url.URL
		server string
		want   bool
	}{
		{ssh, "devbox", true},
		{ssh, "dev@devbox", true},
		{ssh, "devbox-lan", false},
		{&url.URL{Protocol: url.Protocol_Local}, "devbox", false},
		{&url.URL{Protocol: url.Protocol_Docker, Host: "devbox"}, "devbox", false},
		{nil, "devbox", false},
	} {
		if got := reaches(test.u, test.server); got != test.want {
			t.Errorf("reaches(%v, %q) = %v", test.u, test.server, got)
		}
	}
}
