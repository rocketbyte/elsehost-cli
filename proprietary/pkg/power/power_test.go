// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

//go:build !windows

package power

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// standIn is a server made of files: a stand-in ssh runs scripts on this
// computer while the file "on" exists, and fails as ssh does otherwise.
type standIn struct {
	t      *testing.T
	folder string
}

func newStandIn(t *testing.T, on bool) *standIn {
	t.Helper()
	folder := t.TempDir()
	s := &standIn{t: t, folder: folder}
	s.write("bin/ssh", `#!/bin/sh
if [ -f "`+folder+`/refuses" ]; then echo "me@devbox: Permission denied (publickey)." >&2; exit 255; fi
if [ ! -f "`+folder+`/on" ]; then echo "ssh: connect to host devbox port 22: Host is down" >&2; exit 255; fi
HOME="`+folder+`/home" PATH="`+folder+`/bin:$PATH" exec sh -s
`)
	s.write("bin/docker", `#!/bin/sh
case $1 in
ps) cat "`+folder+`/containers" ;;
esac
`)
	s.write("containers", "")
	if on {
		s.write("on", "")
	}
	t.Setenv("MUTAGEN_SSH_PATH", filepath.Join(folder, "bin"))
	t.Setenv("MUTAGEN_DATA_DIRECTORY", filepath.Join(folder, "data"))
	previous := pollInterval
	pollInterval = 10 * time.Millisecond
	t.Cleanup(func() { pollInterval = previous })
	return s
}

func (s *standIn) write(name, content string) {
	s.t.Helper()
	path := filepath.Join(s.folder, name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0700), os.WriteFile(path, []byte(content), 0700)); err != nil {
		s.t.Fatal(err)
	}
}

func (s *standIn) isOn() bool {
	_, err := os.Stat(filepath.Join(s.folder, "on"))
	return err == nil
}

// use sets commands that turn the stand-in on and off.
func (s *standIn) use(change func(*Settings)) {
	s.t.Helper()
	if _, err := Set("devbox", func(settings *Settings) error {
		settings.On = "touch '" + s.folder + "/on'"
		settings.Off = "rm '" + s.folder + "/on'"
		if change != nil {
			change(settings)
		}
		return nil
	}); err != nil {
		s.t.Fatal(err)
	}
}

func TestTurnOnAndOff(t *testing.T) {
	server := newStandIn(t, false)
	server.use(func(settings *Settings) {
		// The server's name comes in the environment, and the server
		// takes a moment to answer.
		settings.On = `[ "$ELSEHOST_SERVER" = devbox ] && (sleep 0.2; ` + settings.On + `) &`
	})
	controller, ctx := &Controller{}, context.Background()
	for _, expected := range []bool{true, false} {
		if changed, err := controller.TurnOn(ctx, "devbox", TriggerCommand); err != nil || changed != expected || !server.isOn() {
			t.Fatalf("turning on: changed %v, %v", changed, err)
		}
	}
	for _, expected := range []bool{true, false} {
		if changed, err := controller.TurnOff(ctx, "devbox", TriggerProject, false); err != nil || changed != expected || server.isOn() {
			t.Fatalf("turning off: changed %v, %v", changed, err)
		}
	}
	servers, err := Load()
	if last := servers["devbox"].Last; err != nil || last == nil || last.Action != "off" || last.Trigger != TriggerProject || last.Error != "" {
		t.Errorf("recorded %+v, %v", last, err)
	}
}

func TestTurnOnFailures(t *testing.T) {
	server := newStandIn(t, false)
	turnOn := func() string {
		_, err := (&Controller{}).TurnOn(context.Background(), "devbox", TriggerCommand)
		if err == nil {
			t.Fatal("turning on succeeded")
		}
		return err.Error()
	}
	if problem := turnOn(); !strings.Contains(problem, "eh power set devbox --on") {
		t.Errorf("without a command: %s", problem)
	}
	server.use(func(settings *Settings) { settings.On = "echo no such plug >&2; exit 3" })
	if problem := turnOn(); !strings.Contains(problem, "no such plug") {
		t.Errorf("with a failing command: %s", problem)
	}
	if servers, _ := Load(); servers["devbox"].Last == nil || servers["devbox"].Last.Error == "" {
		t.Error("the failure wasn't recorded")
	}
	// A server that refuses the login is on, so the command doesn't run.
	server.write("refuses", "")
	server.use(func(settings *Settings) { settings.On = "touch '" + server.folder + "/ran'" })
	if problem := turnOn(); !strings.Contains(problem, "rejected the login") {
		t.Errorf("with a refused login: %s", problem)
	}
	if _, err := os.Stat(filepath.Join(server.folder, "ran")); err == nil {
		t.Error("the command ran for a server that's on")
	}
}

func TestTurnOffKeepsServersInUse(t *testing.T) {
	server := newStandIn(t, true)
	server.use(nil)
	turnOff := func(controller *Controller) []string {
		t.Helper()
		_, err := controller.TurnOff(context.Background(), "devbox", TriggerCommand, false)
		var inUse *InUseError
		if !errors.As(err, &inUse) || !server.isOn() {
			t.Fatalf("got %v, on is %v", err, server.isOn())
		}
		return inUse.By
	}
	home := filepath.Join(server.folder, "home")
	server.write("containers", "shop "+home+"/offload/shop/.elsehost\nshop "+home+"/offload/shop/.elsehost\nother /srv/other\n")
	if by := turnOff(&Controller{}); !slices.Equal(by, []string{"shop"}) {
		t.Errorf("in use by %v", by)
	}

	// Containers that aren't Elsehost projects don't keep it on, but
	// syncs and projects that are starting do.
	server.write("containers", "other /srv/other\n")
	syncs := func(context.Context, string) ([]string, error) { return []string{"the sync of notes"}, nil }
	if by := turnOff(&Controller{Syncs: syncs}); !slices.Equal(by, []string{"the sync of notes"}) {
		t.Errorf("in use by %v", by)
	}

	// Nothing is turned off when its use can't be determined.
	server.write("bin/docker", "#!/bin/sh\necho 'permission denied' >&2; exit 1\n")
	if _, err := (&Controller{}).TurnOff(context.Background(), "devbox", TriggerCommand, false); err == nil || !server.isOn() {
		t.Errorf("turned off without knowing its use: %v", err)
	}
	if changed, err := (&Controller{}).TurnOff(context.Background(), "devbox", TriggerCommand, true); err != nil || !changed || server.isOn() {
		t.Errorf("forced: changed %v, %v", changed, err)
	}
}

// TestTurnOffWaitsForStartingProjects reserves the server in another process,
// as "eh up" does, because a process can't see its own file locks.
func TestTurnOffWaitsForStartingProjects(t *testing.T) {
	if os.Getenv("POWER_TEST_RESERVE") != "" {
		if _, err := Reserve("devbox"); err != nil {
			t.Fatal(err)
		}
		os.Stdout.WriteString("reserved\n")
		io.Copy(io.Discard, os.Stdin)
		return
	}
	server := newStandIn(t, true)
	server.use(nil)
	other := exec.Command(os.Args[0], "-test.run=^TestTurnOffWaitsForStartingProjects$")
	other.Env = append(os.Environ(), "POWER_TEST_RESERVE=1")
	input, _ := other.StdinPipe()
	output, _ := other.StdoutPipe()
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(output).ReadString('\n'); line != "reserved\n" {
		t.Fatalf("got %q, %v", line, err)
	}
	var inUse *InUseError
	if _, err := (&Controller{}).TurnOff(context.Background(), "devbox", TriggerCommand, false); !errors.As(err, &inUse) {
		t.Errorf("turned off while a project starts: %v", err)
	}
	// The reservation ends with its process, even if it isn't released.
	other.Process.Kill()
	input.Close()
	other.Wait()
	if changed, err := (&Controller{}).TurnOff(context.Background(), "devbox", TriggerCommand, false); err != nil || !changed {
		t.Errorf("changed %v, %v", changed, err)
	}
}

func TestTurnOffDecidesByTheServer(t *testing.T) {
	server := newStandIn(t, true)
	// Suspending over SSH cuts the connection, which fails the command.
	server.use(func(settings *Settings) { settings.Off += "; exit 255" })
	if changed, err := (&Controller{}).TurnOff(context.Background(), "devbox", TriggerCommand, false); err != nil || !changed {
		t.Errorf("changed %v, %v", changed, err)
	}
}
