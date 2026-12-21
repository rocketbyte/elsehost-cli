// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package listen

import (
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// sample is socket table output for two services, taken from containers on a
// Linux server.
const sample = `offload-service api
  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 1 1 0
   1: 0100007F:2382 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 2 1 0
   2: 0200A8C0:1F90 0100A8C0:C350 01 00000000:00000000 00:00000000 00000000  1000        0 3 1 0
  sl  local_address                         remote_address                        st
   0: 00000000000000000000000001000000:2382 00000000000000000000000000000000:0000 0A 0 0
   1: 0000000000000000FFFF00000100007F:22B8 00000000000000000000000000000000:0000 0A 0 0
offload-service worker
`

func TestParse(t *testing.T) {
	got := Parse(sample)
	want := map[string][]Listener{
		"api": {
			// 0.0.0.0:8080; the established connection on 8080 is ignored.
			{Port: 8080},
			// ::ffff:127.0.0.1 only.
			{Port: 8888, Loopback: true},
			// 127.0.0.1 and ::1 only.
			{Port: 9090, Loopback: true},
		},
		"worker": {},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse = %+v, want %+v", got, want)
	}
}

func TestParseMergesInterfaces(t *testing.T) {
	// A port that's open on any interface isn't loopback only.
	got := Parse("offload-service web\n 0: 0100007F:0BB8 00000000:0000 0A\n 1: 00000000000000000000000000000000:0BB8 0 0A\n")
	if want := []Listener{{Port: 3000}}; !reflect.DeepEqual(got["web"], want) {
		t.Errorf("web = %+v, want %+v", got["web"], want)
	}
}

func TestScriptRejectsUnsafeInput(t *testing.T) {
	for _, input := range [][3]string{
		{"~/offload/a;rm", ".offload/compose.yaml", "api"},
		{"~/offload/app", "-f", "api"},
		{"~/offload/app", ".offload/compose.yaml", "api;reboot"},
		{"~/offload/app", ".offload/compose.yaml", "$(x)"},
	} {
		if _, err := Script(input[0], input[1], []string{input[2]}); err == nil {
			t.Errorf("Script accepted %q", input)
		}
	}
}

// TestScriptRuns runs the probe script with a fake docker command, checking
// that containers without a process ID are skipped.
func TestScriptRuns(t *testing.T) {
	// The script runs on Linux servers, with POSIX paths.
	if runtime.GOOS == "windows" {
		t.Skip("the probe script runs on POSIX servers")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no shell")
	}
	bin := t.TempDir()
	fake := `#!/bin/sh
case "$1" in
  compose) echo running; echo stopped ;;
  inspect) if [ "$4" = running ]; then echo 1; else echo 0; fi ;;
esac
`
	if err := os.WriteFile(bin+"/docker", []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	script, err := Script(t.TempDir(), ".offload/compose.yaml", []string{"api"})
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("sh", "-c", script)
	command.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("script failed: %v\n%s", err, output)
	}
	// One marker, for the running container only (the stopped one has PID 0).
	if count := strings.Count(string(output), serviceMarker+"api"); count != 1 {
		t.Errorf("found %d markers, want 1:\n%s", count, output)
	}
}
