// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/autoconfig"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/compose"
)

func TestSummarizeLocalProjectFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("this computer runs projects on macOS and Linux only")
	}
	composeProject, err := compose.Parse([]byte("services:\n  web:\n    image: nginx\n    ports: [\"127.0.0.1:8080:80\"]\n"),
		func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(t.TempDir(), "site")
	plan, err := autoconfig.NewPlan(composeProject, autoconfig.Options{
		Server: "local", ProjectDirectory: directory, ComposeFile: "compose.yaml",
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "elsehost.yaml")
	if err := os.WriteFile(path, plan.Render(), 0o600); err != nil {
		t.Fatal(err)
	}
	summary, err := summarizeProjectFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if summary.server != "local" {
		t.Errorf("server = %q, want local", summary.server)
	}
}

func TestIsLocalCopy(t *testing.T) {
	home, _ := os.UserHomeDir()
	for endpoint, want := range map[string]bool{
		"~/offload/site":                            true,
		filepath.Join(home, "offload", "site"):      true,
		"..":                                        false,
		filepath.Join(home, "projects", "site"):     false,
		filepath.Join(home, "offload", "a", "deep"): false,
		"devbox:~/offload/site":                     false,
	} {
		if got := isLocalCopy(endpoint); got != want {
			t.Errorf("isLocalCopy(%q) = %v, want %v", endpoint, got, want)
		}
	}
}
