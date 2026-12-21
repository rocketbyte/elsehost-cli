// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

// testToken is a well-formed token with a made-up secret.
var testToken = base64.StdEncoding.EncodeToString([]byte(
	`{"a":"0123456789abcdef0123456789abcdef","t":"6ff42ae2-765d-4adf-8112-31c55c1551ef","s":"c2VjcmV0LXNlY3JldC1zZWNyZXQ="}`))

func TestParseToken(t *testing.T) {
	for _, text := range []string{
		testToken,
		"  " + testToken + "\n",
		"cloudflared.exe service install " + testToken,
		"cloudflared tunnel run --token " + testToken,
		"sudo cloudflared service install --token " + testToken,
	} {
		token, err := ParseToken(text)
		if err != nil {
			t.Errorf("%q: %v", text, err)
			continue
		}
		if token.TunnelID != "6ff42ae2-765d-4adf-8112-31c55c1551ef" {
			t.Errorf("%q: tunnel id %q", text, token.TunnelID)
		}
	}
}

func TestParseTokenRejects(t *testing.T) {
	for _, text := range []string{
		"",
		"not-a-token",
		base64.StdEncoding.EncodeToString([]byte(`{"a":"x","t":"not-a-uuid","s":"y"}`)),
		base64.StdEncoding.EncodeToString([]byte(`{"a":"x","t":"6ff42ae2-765d-4adf-8112-31c55c1551ef"}`)),
		strings.Repeat("A", 5000),
	} {
		if _, err := ParseToken(text); err == nil {
			t.Errorf("%q was accepted", text)
		} else if text != "" && strings.Contains(err.Error(), text) {
			t.Errorf("the error repeats the input: %v", err)
		}
	}
}

func TestTokenIsNeverPrinted(t *testing.T) {
	token, err := ParseToken(testToken)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"%v", "%s", "%+v", "%#v"} {
		if printed := fmt.Sprintf(format, token); strings.Contains(printed, testToken) || strings.Contains(printed, "c2VjcmV0") {
			t.Errorf("%s prints the secret: %s", format, printed)
		}
	}
}
