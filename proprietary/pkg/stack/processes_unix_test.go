// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

//go:build !windows

package stack

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestEntrypointSupervisesProcesses runs the entrypoint with two processes:
// one keeps running, and one exits and is restarted. Stopping the entrypoint
// stops both.
func TestEntrypointSupervisesProcesses(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("runs as a regular user")
	}
	dir := t.TempDir()
	entrypoint := filepath.Join(dir, "entrypoint.sh")
	if err := os.WriteFile(entrypoint, []byte(entrypointScript), 0o755); err != nil {
		t.Fatal(err)
	}
	command := exec.Command("/bin/sh", entrypoint, "echo setup > setup.txt")
	command.Dir = dir
	command.Env = append(os.Environ(),
		"HOME="+filepath.Join(dir, "home"), "TMPDIR="+dir, "OFFLOAD_SERVICE=dev",
		"OFFLOAD_PROCESS_COUNT=2",
		"OFFLOAD_PROCESS_1_NAME=web", "OFFLOAD_PROCESS_1=echo serving; sleep 30",
		"OFFLOAD_PROCESS_2_NAME=job", "OFFLOAD_PROCESS_2=sleep 300 & printf 'ran\\nno newline'; exit 3",
	)
	// The entrypoint stops its processes by signaling its process group, so
	// it gets its own.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	output := &syncBuffer{}
	command.Stdout, command.Stderr = output, output
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	// Wait for the job's second restart, which also shows that the web
	// process has kept running.
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if strings.Contains(output.String(), "restarting in 2s") {
			break
		}
	}
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		t.Fatalf("the entrypoint didn't stop:\n%s", output.String())
	}

	text := output.String()
	for _, want := range []string{
		"offload: before: echo setup > setup.txt",
		"web | offload: starting: echo serving; sleep 30",
		"web | serving",
		"job | ran",
		"job | no newline",
		"job | offload: exited with status 3; restarting in 1s",
		// The quick exit doubles the wait before the next restart.
		"job | offload: exited with status 3; restarting in 2s",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output is missing %q:\n%s", want, text)
		}
	}
	if strings.Count(text, "web | offload: starting") != 1 {
		t.Errorf("the running process was restarted:\n%s", text)
	}
	if _, err := os.Stat(filepath.Join(dir, "setup.txt")); err != nil {
		t.Error("the setup step didn't run")
	}
	// A process's leftovers (the job's "sleep 300") stop with it, where
	// processes get their own sessions.
	t.Cleanup(func() { exec.Command("pkill", "-f", "^sleep 300$").Run() })
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Log("setsid isn't installed, so leftovers aren't checked")
	} else if output, _ := exec.Command("pgrep", "-f", "^sleep 300$").Output(); len(output) > 0 {
		exec.Command("pkill", "-f", "^sleep 300$").Run()
		t.Errorf("a process's leftovers kept running: %s", output)
	}
	// Nothing is left running in the process group.
	if err := syscall.Kill(-command.Process.Pid, 0); err == nil {
		syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		t.Error("processes were left running")
	}
}

// syncBuffer is a bytes.Buffer that's safe to read while a command writes
// to it.
type syncBuffer struct {
	mutex  sync.Mutex
	buffer bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return b.buffer.Write(p)
}

func (b *syncBuffer) String() string {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return b.buffer.String()
}
