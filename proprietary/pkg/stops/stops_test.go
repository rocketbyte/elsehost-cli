// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

//go:build !windows

package stops

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// server is a stand-in for a server: scripts run on this computer while the
// file "on" exists, and docker reports one container if "created" has a time.
func server(t *testing.T) (folder string) {
	t.Helper()
	folder = t.TempDir()
	for name, content := range map[string]string{
		"ssh": "#!/bin/sh\necho asked >>'" + folder + "/asked'\n[ -f '" + folder + "/on' ] || { echo 'ssh: connect to host devbox port 22: Host is down' >&2; exit 255; }\n" +
			"PATH=\"" + folder + "/bin:$PATH\" exec sh -s\n",
		"docker": "#!/bin/sh\ncase $1 in\nps) [ ! -f '" + folder + "/created' ] || echo c1 ;;\ninspect) cat '" + folder + "/created' ;;\nesac\n",
	} {
		write(t, filepath.Join(folder, "bin", name), content)
	}
	t.Setenv("MUTAGEN_SSH_PATH", filepath.Join(folder, "bin"))
	t.Setenv("MUTAGEN_DATA_DIRECTORY", filepath.Join(folder, "data"))
	return folder
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0700), os.WriteFile(path, []byte(content), 0700)); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// finish returns the outcomes that Finish reports.
func finish() (outcomes []error) {
	Finish(context.Background(), nil, func(_ Stop, err error) { outcomes = append(outcomes, err) })
	return outcomes
}

func TestFinishWaitsForTheServer(t *testing.T) {
	folder := server(t)
	stopped := filepath.Join(folder, "stopped")
	add := func(project, script string, requested time.Time) {
		t.Helper()
		if err := Add(Stop{Server: "devbox", Project: project, Requested: requested, Script: script}); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(folder, "created"), "2020-01-01T00:00:00.123456789Z\n")
	add("shop", "touch '"+stopped+"'\n", time.Now())
	add("blog", "true\n", time.Now())
	if outcomes := finish(); len(outcomes) != 0 || exists(stopped) {
		t.Fatalf("a server that's off: %v", outcomes)
	}
	if asked, _ := os.ReadFile(filepath.Join(folder, "asked")); string(asked) != "asked\n" {
		t.Errorf("a server that's off was asked more than once: %q", asked)
	}
	write(t, filepath.Join(folder, "on"), "")
	if outcomes := finish(); len(outcomes) != 2 || outcomes[0] != nil || outcomes[1] != nil || !exists(stopped) {
		t.Fatalf("a server that's back: %v, stopped %v", outcomes, exists(stopped))
	}
	if outcomes := finish(); len(outcomes) != 0 {
		t.Errorf("finished stops ran again: %v", outcomes)
	}

	// A failure on the server is tried again.
	add("shop", "exit 3\n", time.Now())
	for range 2 {
		if outcomes := finish(); len(outcomes) != 1 || outcomes[0] == nil {
			t.Errorf("a failing stop: %v", outcomes)
		}
	}
	// Servers that never come back are dropped.
	add("shop", "exit 3\n", time.Now().Add(-keepFor-time.Hour))
	if outcomes := finish(); len(outcomes) != 1 || outcomes[0] == nil {
		t.Errorf("an old stop: %v", outcomes)
	}
	if outcomes := finish(); len(outcomes) != 0 {
		t.Errorf("an old stop stayed: %v", outcomes)
	}
}

// TestFinishSparesProjectsThatStartedAgain checks that a late stop never stops
// a project that runs again.
func TestFinishSparesProjectsThatStartedAgain(t *testing.T) {
	folder := server(t)
	stopped := filepath.Join(folder, "stopped")
	stop := Stop{Server: "devbox", Project: "shop", Requested: time.Now(), Script: "touch '" + stopped + "'\n"}
	write(t, filepath.Join(folder, "on"), "")

	// From another computer: its containers are newer than the stop.
	if err := Add(stop); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(folder, "created"), "2020-01-01T00:00:00Z\n"+time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)+"\n")
	if outcomes := finish(); len(outcomes) != 1 || outcomes[0] != nil || exists(stopped) {
		t.Errorf("started from another computer: %v, stopped %v", outcomes, exists(stopped))
	}

	// From this computer: "eh up" forgets the stop.
	os.Remove(filepath.Join(folder, "created"))
	if err := errors.Join(Add(stop), Forget("devbox", "shop"), Forget("devbox", "shop")); err != nil {
		t.Fatal(err)
	}
	if outcomes := finish(); len(outcomes) != 0 || exists(stopped) {
		t.Errorf("a forgotten stop: %v, stopped %v", outcomes, exists(stopped))
	}
	if err := Add(Stop{Server: "devbox", Project: "x'; rm -rf ~"}); err == nil {
		t.Error("an invalid project name was accepted")
	}
}
