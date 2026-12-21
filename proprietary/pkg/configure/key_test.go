// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package configure

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const testKey = "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123456789"

func TestParseAPIKey(t *testing.T) {
	if key, err := ParseAPIKey("  " + testKey + "\n"); err != nil || key != testKey {
		t.Fatalf("valid key: %q, %v", key, err)
	}
	if _, err := ParseAPIKey("sk-ant-oat01-abcdefghijklmnopqrstuvwxyz"); !errors.Is(err, errSubscriptionToken) {
		t.Errorf("subscription token: %v", err)
	}
	for _, text := range []string{"", "hello", "sk-ant-short", "sk-ant-api03-has space inside it", "pk-live-abcdefghijklmnopqrstuvwxyz"} {
		_, err := ParseAPIKey(text)
		if !errors.Is(err, errInvalidAPIKey) {
			t.Errorf("%q: %v", text, err)
		}
		if err != nil && text != "" && strings.Contains(err.Error(), text) {
			t.Errorf("the error repeats what it was given: %v", err)
		}
	}
}

func TestEnvironmentUsesOnlyTheKey(t *testing.T) {
	got := environment([]string{
		"PATH=/bin",
		"CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-subscription",
		"ANTHROPIC_AUTH_TOKEN=bearer",
		"ANTHROPIC_API_KEY=sk-ant-api03-someone-else",
		"HOME=/home/dev",
	}, testKey)
	want := []string{"PATH=/bin", "HOME=/home/dev", "ANTHROPIC_API_KEY=" + testKey}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("environment:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestRunNeedsAKey(t *testing.T) {
	_, err := Run(context.Background(), &Options{Claude: &Claude{Path: "claude"}, Directory: t.TempDir()}, func(Event) {})
	if !errors.Is(err, ErrNoAPIKey) {
		t.Fatalf("error: %v", err)
	}
}

// TestRunGivesClaudeTheKey runs a stand-in for Claude Code that records the
// credentials it was given.
func TestRunGivesClaudeTheKey(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	directory := t.TempDir()
	record := filepath.Join(directory, "credentials")
	claude := filepath.Join(directory, "claude")
	script := "#!/bin/sh\nprintf 'key=%s oauth=%s\\n' \"$ANTHROPIC_API_KEY\" \"$CLAUDE_CODE_OAUTH_TOKEN\" > " + record + "\n"
	if err := os.WriteFile(claude, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "sk-ant-oat01-subscription")
	_, _ = Run(context.Background(), &Options{Claude: &Claude{Path: claude}, Directory: directory, APIKey: testKey}, func(Event) {})
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(data)), "key="+testKey+" oauth="; got != want {
		t.Errorf("Claude Code got %q, want %q", got, want)
	}
}
