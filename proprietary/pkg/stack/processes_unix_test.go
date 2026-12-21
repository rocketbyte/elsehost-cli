// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

//go:build !windows

package stack

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestEntrypointHandsProcessesToSupervisor checks that the entrypoint runs
// the setup steps, then execs process-compose with the service's
// configuration, headless, with its control server on a Unix socket (not a
// TCP port, which the service's apps may need), and with the selected
// processes.
func TestEntrypointHandsProcessesToSupervisor(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("runs as a regular user")
	}
	project := t.TempDir()
	writeFile(t, filepath.Join(project, Entrypoint), entrypointScript, 0o755)
	// A stand-in for process-compose that records how it was started.
	writeFile(t, filepath.Join(project, ToolsDir, Supervisor.Name),
		"#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$OFFLOAD_TEST_ARGS\"\n", 0o755)

	args := filepath.Join(project, "args.txt")
	command := exec.Command("/bin/sh", filepath.Join(project, Entrypoint), "echo setup > setup.txt")
	command.Dir = project
	command.Env = append(os.Environ(),
		"HOME="+filepath.Join(project, Home), "OFFLOAD_SERVICE=dev",
		"OFFLOAD_PROCESSES=/workspace/.offload/processes/dev.yaml", "OFFLOAD_SELECTED=api worker", "OFFLOAD_TEST_ARGS="+args)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("entrypoint failed: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "offload: before: echo setup > setup.txt") {
		t.Errorf("the setup step isn't announced:\n%s", output)
	}
	if _, err := os.Stat(filepath.Join(project, "setup.txt")); err != nil {
		t.Error("the setup step didn't run")
	}
	recorded, err := os.ReadFile(args)
	if err != nil {
		t.Fatalf("process-compose wasn't started:\n%s", output)
	}
	want := "up\n--config\n/workspace/.offload/processes/dev.yaml\n--tui=false\n--use-uds\n--unix-socket\n" + ProcessesSocket +
		"\n--disable-dotenv\n--log-file\n" + filepath.Join(project, Home, ".cache/offload/process-compose-dev.log") + "\napi\nworker\n"
	if string(recorded) != want {
		t.Errorf("process-compose started with:\n%s\nwant:\n%s", recorded, want)
	}

	// Without process-compose, the service fails with what to do.
	os.Remove(filepath.Join(project, ToolsDir, Supervisor.Name))
	again := exec.Command(command.Path, command.Args[1:]...)
	again.Dir, again.Env = command.Dir, command.Env
	output, err = again.CombinedOutput()
	if err == nil || !strings.Contains(string(output), `run "offload up" again`) {
		t.Errorf("missing process-compose: err %v, output:\n%s", err, output)
	}
}

// TestToolsScript runs the generated install script against a stand-in
// curl, and checks that it installs the tool, reuses its download, and
// refuses an archive with the wrong checksum.
func TestToolsScript(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar isn't installed")
	}
	work := t.TempDir()
	archive := filepath.Join(work, "tool.tar.gz")
	writeArchive(t, archive, "demo", "#!/bin/sh\necho demo tool\n")
	content, _ := os.ReadFile(archive)
	sum := sha256.Sum256(content)
	tool := Tool{
		Name: "demo", Version: "v1.0.0", URL: "https://example.com/{version}/demo_{arch}.tar.gz",
		SHA256: map[string]string{"amd64": hex.EncodeToString(sum[:]), "arm64": hex.EncodeToString(sum[:])},
	}

	bin := filepath.Join(work, "bin")
	downloads := filepath.Join(work, "downloads.txt")
	writeFile(t, filepath.Join(bin, "curl"), `#!/bin/sh
while [ "$#" -gt 1 ]; do
  case "$1" in -o) out=$2; shift ;; esac
  shift
done
echo "$1" >> "`+downloads+`"
cp "$OFFLOAD_TEST_ARCHIVE" "$out"
`, 0o755)
	// The project is reused, as on every "offload up" after the first.
	project := t.TempDir()
	run := func(t *testing.T, script []byte) ([]byte, error) {
		writeFile(t, filepath.Join(project, ToolsScript), string(script), 0o644)
		command := exec.Command("/bin/sh", ToolsScript)
		command.Dir = project
		command.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"),
			"HOME="+filepath.Join(work, "home"), "XDG_CACHE_HOME=", "OFFLOAD_TEST_ARCHIVE="+archive)
		output, err := command.CombinedOutput()
		if err == nil {
			if installed, runErr := exec.Command(filepath.Join(project, ToolsDir, "demo")).Output(); runErr != nil || string(installed) != "demo tool\n" {
				t.Errorf("the installed tool printed %q (%v)", installed, runErr)
			}
		}
		return output, err
	}

	for i := 0; i < 2; i++ {
		if output, err := run(t, toolsScript(tool)); err != nil {
			t.Fatalf("install %d failed: %v\n%s", i+1, err, output)
		}
	}
	if recorded, _ := os.ReadFile(downloads); strings.Count(string(recorded), "\n") != 1 ||
		!strings.Contains(string(recorded), "https://example.com/v1.0.0/demo_") {
		t.Errorf("downloads = %q, want one, from the release", recorded)
	}

	// A project whose tool was copied (not linked) keeps working too.
	installed := filepath.Join(project, ToolsDir, "demo")
	copied, _ := os.ReadFile(installed)
	os.Remove(installed)
	writeFile(t, installed, string(copied), 0o755)
	if output, err := run(t, toolsScript(tool)); err != nil {
		t.Fatalf("reinstall over a copy failed: %v\n%s", err, output)
	}

	tool.Version = "v2.0.0"
	tool.SHA256 = map[string]string{"amd64": strings.Repeat("0", 64), "arm64": strings.Repeat("0", 64)}
	if output, err := run(t, toolsScript(tool)); err == nil || !strings.Contains(string(output), "expected "+strings.Repeat("0", 64)) {
		t.Errorf("a wrong checksum was accepted: %v\n%s", err, output)
	}
}

// writeFile writes a file, creating its folder.
func writeFile(t *testing.T, name, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// writeArchive writes a .tar.gz with one executable file.
func writeArchive(t *testing.T, name, file, content string) {
	t.Helper()
	var buffer bytes.Buffer
	zipped := gzip.NewWriter(&buffer)
	archive := tar.NewWriter(zipped)
	if err := archive.WriteHeader(&tar.Header{Name: file, Mode: 0o755, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	archive.Write([]byte(content))
	archive.Close()
	zipped.Close()
	if err := os.WriteFile(name, buffer.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestProcessCommandStopsLeftovers runs a process command the way
// process-compose does (sh -c, in its own process group) and checks that
// what it leaves running stops when it exits, keeping its exit status.
func TestProcessCommandStopsLeftovers(t *testing.T) {
	command := exec.Command("sh", "-c", processCommand("sleep 300 &\necho started; exit 3"))
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	output, err := command.Output()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 || string(output) != "started\n" {
		t.Fatalf("exit %v, output %q; want status 3", err, output)
	}
	group := command.Process.Pid
	for deadline := time.Now().Add(3 * time.Second); syscall.Kill(-group, 0) == nil; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			syscall.Kill(-group, syscall.SIGKILL)
			t.Fatal("the command's leftover kept running")
		}
	}
}
