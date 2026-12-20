// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/stack"
)

// legacyProject creates a project from before the rename: offload.yml and
// .offload, with a session lock that's non-empty when it's running.
func legacyProject(t *testing.T, running bool) string {
	t.Helper()
	t.Cleanup(func() { stack.UseDir(stack.CurrentDir) })
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "offload.yml"), []byte("version: 1\nservices:\n  web:\n    image: nginx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(directory, ".offload"), 0o755); err != nil {
		t.Fatal(err)
	}
	lock := ""
	if running {
		lock = "project identifier"
	}
	if err := os.WriteFile(filepath.Join(directory, ".offload", "session.yml.lock"), []byte(lock), 0o600); err != nil {
		t.Fatal(err)
	}
	return directory
}

// TestStateDirRenamedWhenStopped checks that a stopped project's .offload
// becomes .elsehost, keeping its files.
func TestStateDirRenamedWhenStopped(t *testing.T) {
	directory := legacyProject(t, false)
	if _, err := openProject(directory); err != nil {
		t.Fatal(err)
	}
	if stack.Dir != stack.CurrentDir {
		t.Errorf("uses %s, expected %s", stack.Dir, stack.CurrentDir)
	}
	if isDirectory(filepath.Join(directory, ".offload")) || !isDirectory(filepath.Join(directory, ".elsehost")) {
		t.Error(".offload wasn't renamed to .elsehost")
	}
	if _, err := os.Stat(filepath.Join(directory, ".elsehost", "session.yml.lock")); err != nil {
		t.Error("the lock file didn't move with the folder:", err)
	}
}

// TestStateDirKeptWhileRunning checks that a running project keeps using
// .offload, and is renamed once it stops.
func TestStateDirKeptWhileRunning(t *testing.T) {
	directory := legacyProject(t, true)
	folder, err := openProject(directory)
	if err != nil {
		t.Fatal(err)
	}
	if stack.Dir != stack.LegacyDir || !isDirectory(filepath.Join(directory, ".offload")) {
		t.Fatalf("a running project's folder was moved (uses %s)", stack.Dir)
	}
	if !folder.running() {
		t.Error("the running project isn't seen as running")
	}

	// Stopping empties the lock; the next command renames the folder.
	if err := os.WriteFile(filepath.Join(directory, ".offload", "session.yml.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openProject(directory); err != nil {
		t.Fatal(err)
	}
	if stack.Dir != stack.CurrentDir || !isDirectory(filepath.Join(directory, ".elsehost")) {
		t.Error("the stopped project wasn't renamed")
	}
}

// TestStateDirNew checks that a new project uses .elsehost, and that one
// with both folders uses .elsehost and leaves .offload alone.
func TestStateDirNew(t *testing.T) {
	t.Cleanup(func() { stack.UseDir(stack.CurrentDir) })
	directory := t.TempDir()
	if _, err := openProject(directory); err != nil {
		t.Fatal(err)
	}
	if stack.Dir != stack.CurrentDir || stack.SessionFile != ".elsehost/session.yml" {
		t.Errorf("a new project uses %s (%s)", stack.Dir, stack.SessionFile)
	}
	for _, name := range []string{".elsehost", ".offload"} {
		if err := os.MkdirAll(filepath.Join(directory, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := openProject(directory); err != nil {
		t.Fatal(err)
	}
	if stack.Dir != stack.CurrentDir || !isDirectory(filepath.Join(directory, ".offload")) {
		t.Error("with both folders, .elsehost should be used and .offload left alone")
	}
}
