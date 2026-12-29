// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rocketbyte/elsehost-cli/pkg/synchronization"
	"github.com/rocketbyte/elsehost-cli/pkg/url"
)

func TestLostProject(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "shop")
	lock := filepath.Join(folder, ".elsehost", "session.yml.lock")
	write := func(identifier string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(lock, []byte(identifier), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	session := func(directory string) *synchronization.Session {
		return &synchronization.Session{Alpha: &url.URL{Path: directory}, Beta: &url.URL{Path: "~/offload/shop"}}
	}
	sessions := map[string]*synchronization.Session{"old": session(folder)}
	write("old")
	if lostProject(folder, "old") {
		t.Error("a running project is lost")
	}
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	if !lostProject(folder, "old") || startedAgain("old", sessions) {
		t.Error("a project whose folder was deleted isn't lost, or runs again")
	}
	// The folder's disk isn't there, so nothing is known.
	if lostProject(filepath.Join(folder, "shop"), "old") {
		t.Error("a project on a disk that isn't mounted is lost")
	}
	// Started again after its state was deleted: only the old connections end.
	write("new")
	if !lostProject(folder, "old") || !startedAgain("old", sessions) {
		t.Error("the project that runs again would be stopped")
	}
	// Started again from another folder.
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	sessions["new"] = session(folder + "-moved")
	if !startedAgain("old", sessions) {
		t.Error("the project that runs from another folder would be stopped")
	}
}

func TestServerScript(t *testing.T) {
	script := serverScript("devbox", []string{
		`cd .. && sh -c 'npm run local'`,
		`ssh devbox "cd ~/offload/shop && sh before_stop-1.sh" || echo "The hook failed."`,
		`ssh other "never"`,
		`ssh devbox "sh stop.sh"`,
	})
	want := "(cd ~/offload/shop && sh before_stop-1.sh) </dev/null || true\n(sh stop.sh) </dev/null || exit 1\n"
	if script != want {
		t.Errorf("script:\n%s\nwant:\n%s", script, want)
	}
	if strings.Contains(script, "local") {
		t.Error("a local command would run on the server")
	}
}
