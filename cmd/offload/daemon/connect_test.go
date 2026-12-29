//go:build !windows

package daemon

import (
	"bufio"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/rocketbyte/elsehost-cli/pkg/daemon"
)

// holdLockVariable makes the test binary act as a daemon that no longer accepts
// connections but is still closing its sessions. It has to be another process,
// because POSIX locks don't exclude the process that holds them.
const holdLockVariable = "OFFLOAD_TEST_HOLD_DAEMON_LOCK"

// TestMain is the entry point for tests.
func TestMain(m *testing.M) {
	if os.Getenv(holdLockVariable) != "" {
		lock, err := daemon.AcquireLock()
		if err != nil {
			os.Exit(1)
		}
		os.Stdout.WriteString("locked\n")
		time.Sleep(700 * time.Millisecond)
		lock.Release()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestWaitForDaemonExitWaitsForLock tests that waitForDaemonExit waits until a
// new daemon can acquire the daemon lock.
func TestWaitForDaemonExitWaitsForLock(t *testing.T) {
	// Socket paths have to be short, which those from t.TempDir aren't.
	directory, err := os.MkdirTemp("/tmp", "eh")
	if err != nil {
		t.Fatal("unable to create data directory:", err)
	}
	defer os.RemoveAll(directory)
	t.Setenv("MUTAGEN_DATA_DIRECTORY", directory)

	// Start the process that holds the lock.
	holder := exec.Command(os.Args[0])
	holder.Env = append(os.Environ(), holdLockVariable+"=1")
	output, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal("unable to redirect output:", err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal("unable to start lock holder:", err)
	}
	defer holder.Wait()
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "locked\n" {
		t.Fatal("lock not acquired by holder:", err)
	}

	// Wait for it to exit and ensure that the lock is available.
	endpoint, err := daemon.EndpointPath()
	if err != nil {
		t.Fatal("unable to compute endpoint path:", err)
	}
	if err := waitForDaemonExit(endpoint); err != nil {
		t.Fatal("waiting failed:", err)
	}
	lock, err := daemon.AcquireLock()
	if err != nil {
		t.Fatal("a new daemon couldn't start:", err)
	}
	lock.Release()
}
