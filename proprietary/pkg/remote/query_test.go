// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package remote

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeSSH replaces ssh with a script that records its arguments, a line per
// call, and fails as if the connection broke when it's asked to reuse one
// and "broken" exists. It returns the data directory and a call reader.
func fakeSSH(t *testing.T) (string, func() []string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("ssh on Windows can't share connections")
	}
	// Socket paths must be short, which t.TempDir's aren't.
	directory, err := os.MkdirTemp("/tmp", "eh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(directory) })
	script := `#!/bin/sh
echo "$*" >> "` + directory + `/calls"
case "$*" in *ControlPath*) [ -e "` + directory + `/broken" ] && { echo "Connection reset by peer" >&2; exit 255; } ;; esac
exec sh -s
`
	programs := t.TempDir()
	if err := os.WriteFile(filepath.Join(programs, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUTAGEN_SSH_PATH", programs)
	t.Setenv("MUTAGEN_DATA_DIRECTORY", directory)
	return directory, func() []string {
		data, _ := os.ReadFile(filepath.Join(directory, "calls"))
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
}

func TestQuerySharesAConnectionAndRunDoesNot(t *testing.T) {
	directory, calls := fakeSSH(t)
	for _, run := range []func(context.Context, string, string) (*Result, error){Query, Run} {
		if result, err := run(context.Background(), "vps", "echo hello\n"); err != nil || result.Output != "hello\n" {
			t.Fatalf("got %v, %v", result, err)
		}
	}
	got := calls()
	if len(got) != 2 || !strings.Contains(got[0], directory+"/ssh/%C") || strings.Contains(got[1], "Control") {
		t.Errorf("unexpected calls: %q", got)
	}
}

func TestQueryConnectsAgainWhenTheOpenConnectionBroke(t *testing.T) {
	directory, calls := fakeSSH(t)
	if err := os.WriteFile(filepath.Join(directory, "broken"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Without an open connection, the server itself didn't answer.
	if _, err := Query(context.Background(), "vps", "echo hello\n"); !Unreachable(err) || len(calls()) != 1 {
		t.Fatalf("got %v after %d calls", err, len(calls()))
	}
	if err := os.WriteFile(filepath.Join(directory, connectionsDirectory, "socket"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if result, err := Query(context.Background(), "vps", "echo hello\n"); err != nil || result.Output != "hello\n" {
		t.Fatalf("got %v, %v", result, err)
	}
	if got := calls(); len(got) != 3 || strings.Contains(got[2], "Control") {
		t.Errorf("unexpected calls: %q", got)
	}
}

func TestQueryDoesNotShareFromAFolderOthersCanOpen(t *testing.T) {
	directory, calls := fakeSSH(t)
	sockets := filepath.Join(directory, connectionsDirectory)
	if err := os.Mkdir(sockets, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sockets, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Query(context.Background(), "vps", "exit 0\n"); err != nil || strings.Contains(calls()[0], "Control") {
		t.Errorf("got %v with %q", err, calls())
	}
}
