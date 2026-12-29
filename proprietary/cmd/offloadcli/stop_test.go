// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rocketbyte/elsehost-cli/pkg/identifier"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/stack"
)

func TestSyncDataScript(t *testing.T) {
	session, err := identifier.New(identifier.PrefixSynchronization)
	if err != nil {
		t.Fatal(err)
	}
	script := syncDataScript([]string{session, "x; rm -rf ~", ""})
	if strings.Count(script, "\n") != 1 || !strings.Contains(script, "/caches/"+session+"_beta ") ||
		!strings.HasSuffix(script, "/staging/"+session+"-beta\n") {
		t.Errorf("unexpected script:\n%s", script)
	}
	if script := syncDataScript(nil); script != "" {
		t.Errorf("a script without sessions: %q", script)
	}
}

// TestRunningProjectKeepsItsHealthChecks checks that a running project's
// Compose file isn't regenerated with other health checks, which would
// recreate its services.
func TestRunningProjectKeepsItsHealthChecks(t *testing.T) {
	folder := &projectFolder{directory: t.TempDir(), kind: fileManifest}
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(folder.path(path)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(folder.path(path), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(stack.ComposeFile, "      start_interval: 2s\n")
	if folder.usesStartInterval() {
		t.Error("a stopped project uses a start interval before its server is known to support it")
	}
	write(stack.SessionFile+".lock", "proj_x")
	if !folder.running() {
		t.Fatal("the project should count as running")
	}
	if !folder.usesStartInterval() {
		t.Error("a running project lost its start interval")
	}
	write(stack.ComposeFile, "      interval: 2s\n")
	if folder.usesStartInterval() {
		t.Error("a running project gained a start interval")
	}
}
