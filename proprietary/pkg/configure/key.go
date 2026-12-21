// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package configure

import (
	"errors"
	"strings"
)

// Claude Code runs with the developer's own Anthropic API key. Anthropic asks
// products that use Claude to authenticate with API keys, and doesn't allow
// them to use people's Claude subscriptions, so a run never uses the
// subscription Claude Code may be signed in with.

// ErrNoAPIKey is returned when no API key is given.
var ErrNoAPIKey = errors.New("eh configure runs Claude Code with your own Anthropic API key, billed to your Anthropic account: " +
	"create one at https://console.anthropic.com/settings/keys, then pass it with --api-key-file or --api-key-stdin")

// errSubscriptionToken is returned for a subscription token given as a key.
var errSubscriptionToken = errors.New("that's a Claude subscription token, not an API key: " +
	"eh configure needs an Anthropic API key, from https://console.anthropic.com/settings/keys")

// errInvalidAPIKey is returned for anything else that isn't an API key. It
// never repeats what it was given.
var errInvalidAPIKey = errors.New("that isn't an Anthropic API key (they start with sk-ant-): " +
	"create one at https://console.anthropic.com/settings/keys")

// ParseAPIKey checks an Anthropic API key read from a file or standard input,
// and returns it without surrounding whitespace.
func ParseAPIKey(text string) (string, error) {
	key := strings.TrimSpace(text)
	switch {
	case strings.HasPrefix(key, "sk-ant-oat"):
		return "", errSubscriptionToken
	case !strings.HasPrefix(key, "sk-ant-"), len(key) < 20, len(key) > 512:
		return "", errInvalidAPIKey
	}
	for _, character := range key {
		if character <= ' ' || character > '~' {
			return "", errInvalidAPIKey
		}
	}
	return key, nil
}

// subscriptionVariables would make Claude Code use something other than the
// given key: a subscription token, or a bearer token that takes precedence
// over the key.
var subscriptionVariables = []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY"}

// environment returns Claude Code's environment: this process's, without
// other credentials, with the key as ANTHROPIC_API_KEY.
func environment(base []string, key string) []string {
	result := make([]string, 0, len(base)+1)
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		drop := false
		for _, variable := range subscriptionVariables {
			if strings.EqualFold(name, variable) {
				drop = true
				break
			}
		}
		if !drop {
			result = append(result, entry)
		}
	}
	return append(result, "ANTHROPIC_API_KEY="+key)
}
