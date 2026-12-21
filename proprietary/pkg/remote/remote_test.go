// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package remote

import (
	"errors"
	"strings"
	"testing"
)

func TestExplain(t *testing.T) {
	tests := map[string]string{
		"Host key verification failed.":                             "fingerprint",
		"user@vps: Permission denied (publickey).":                  "ssh-copy-id",
		"ssh: Could not resolve hostname nope: not known":           "~/.ssh/config",
		"ssh: connect to host 10.0.0.9 port 22: Connection refused": "SSH server",
	}
	for message, fixFragment := range tests {
		_, fix := Explain("vps", &Error{Err: errors.New("exit status 255"), Stderr: message})
		if !strings.Contains(fix, fixFragment) {
			t.Errorf("for %q: fix %q doesn't mention %q", message, fix, fixFragment)
		}
	}
}
