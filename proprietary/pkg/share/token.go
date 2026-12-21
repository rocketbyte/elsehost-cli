// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// Token is a Cloudflare tunnel token: the credentials of a remotely-managed
// tunnel, as the Cloudflare dashboard shows them ("cloudflared tunnel run
// --token …"). It's a secret: only AccountTag and TunnelID may be shown.
type Token struct {
	// AccountTag is the Cloudflare account id.
	AccountTag string
	// TunnelID is the tunnel's id (a UUID).
	TunnelID string
	// value is the token as given, without surrounding space.
	value string
}

// String implements fmt.Stringer without revealing the secret.
func (t *Token) String() string {
	return "tunnel token for " + t.TunnelID
}

// GoString implements fmt.GoStringer without revealing the secret.
func (t *Token) GoString() string {
	return t.String()
}

// tokenPayload is a token's decoded content.
type tokenPayload struct {
	AccountTag string `json:"a"`
	TunnelID   string `json:"t"`
	Secret     string `json:"s"`
}

// tunnelIDPattern matches tunnel ids.
var tunnelIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// errInvalidToken describes a malformed token without echoing it.
var errInvalidToken = errors.New("that isn't a Cloudflare tunnel token: copy it from the Cloudflare dashboard " +
	"(Networks → Tunnels → your tunnel → the \"cloudflared tunnel run --token\" command); it's the long text after --token")

// ParseToken validates a tunnel token. It accepts the whole command that the
// dashboard offers to copy ("cloudflared service install <token>" or
// "cloudflared tunnel run --token <token>") too. Errors never include the
// token.
func ParseToken(text string) (*Token, error) {
	value := strings.TrimSpace(text)
	// A copied command: the word after --token, or its last word
	// ("cloudflared service install <token>").
	if fields := strings.Fields(value); len(fields) > 1 {
		value = fields[len(fields)-1]
		for i, field := range fields {
			if field == "--token" && i+1 < len(fields) {
				value = fields[i+1]
			}
		}
	}
	if value == "" || len(value) > 4096 {
		return nil, errInvalidToken
	}
	var decoded []byte
	var err error
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if decoded, err = encoding.DecodeString(value); err == nil {
			break
		}
	}
	if err != nil {
		return nil, errInvalidToken
	}
	var payload tokenPayload
	if json.Unmarshal(decoded, &payload) != nil || payload.AccountTag == "" || payload.Secret == "" ||
		!tunnelIDPattern.MatchString(strings.ToLower(payload.TunnelID)) {
		return nil, errInvalidToken
	}
	return &Token{AccountTag: payload.AccountTag, TunnelID: strings.ToLower(payload.TunnelID), value: value}, nil
}

// heredocSafe indicates whether the token can be written with a quoted
// here-document: base64 text never contains a newline, so it can't end the
// document early.
func (t *Token) heredocSafe() bool {
	return !strings.ContainsAny(t.value, "\n\r")
}
