package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"google.golang.org/grpc"

	"github.com/rocketbyte/elsehost-cli/cmd"
	"github.com/rocketbyte/elsehost-cli/cmd/external"

	"github.com/rocketbyte/elsehost-cli/pkg/daemon"
	"github.com/rocketbyte/elsehost-cli/pkg/grpcutil"
	"github.com/rocketbyte/elsehost-cli/pkg/ipc"
	"github.com/rocketbyte/elsehost-cli/pkg/mutagen"
	daemonsvc "github.com/rocketbyte/elsehost-cli/pkg/service/daemon"
)

const (
	// dialTimeout is the timeout to use when attempting to connect to the
	// daemon IPC endpoint.
	dialTimeout = 500 * time.Millisecond
	// autostartWaitInterval is the wait period between reconnect attempts after
	// autostarting the daemon.
	autostartWaitInterval = 100 * time.Millisecond
	// autostartRetryCount is the number of times to try reconnecting after
	// autostarting the daemon.
	autostartRetryCount = 10
)

// Connect creates a new daemon client connection and optionally verifies that
// the daemon version matches the current process' version. If autostart is
// enabled and a daemon from another version is running (such as after an
// update), that daemon is stopped and the current version is started in its
// place. The daemon persists its sessions, so they resume in the new daemon.
func Connect(autostart, enforceVersionMatch bool) (*grpc.ClientConn, error) {
	return connect(autostart, enforceVersionMatch, true)
}

// restartWaitTimeout is how long to wait for a daemon from another version to
// exit after it has been asked to terminate.
const restartWaitTimeout = 10 * time.Second

func connect(autostart, enforceVersionMatch, restartMismatched bool) (*grpc.ClientConn, error) {
	// Compute the path to the daemon IPC endpoint.
	endpoint, err := daemon.EndpointPath()
	if err != nil {
		return nil, fmt.Errorf("unable to compute endpoint path: %w", err)
	}

	// Check if autostart has been disabled programmatically or by an
	// environment variable.
	if external.DisableDaemonAutostart || os.Getenv("MUTAGEN_DISABLE_AUTOSTART") == "1" {
		autostart = false
	}

	// Create a status line printer and defer a clear.
	statusLinePrinter := &cmd.StatusLinePrinter{UseStandardError: true}
	defer statusLinePrinter.BreakIfPopulated()

	// Perform dialing in a loop until failure or success.
	remainingPostAutostatAttempts := autostartRetryCount
	invokedStart := false
	var connection *grpc.ClientConn
	for {
		// Create a context to timeout the dial.
		ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)

		// Attempt to dial.
		connection, err = grpc.DialContext(
			ctx, endpoint,
			grpc.WithInsecure(),
			grpc.WithContextDialer(ipc.DialContext),
			grpc.WithBlock(),
			grpc.WithDefaultCallOptions(
				grpc.MaxCallSendMsgSize(grpcutil.MaximumMessageSize),
				grpc.MaxCallRecvMsgSize(grpcutil.MaximumMessageSize),
			),
		)

		// Cancel the dialing context. If the dialing operation has already
		// succeeded, this has no effect, but it is necessary to clean up the
		// Goroutine that backs the context.
		cancel()

		// Check for errors.
		if err != nil {
			// Handle failure due to timeouts.
			if err == context.DeadlineExceeded {
				// If autostart is enabled, and we have attempts remaining, then
				// try autostarting, waiting, and retrying.
				if autostart && remainingPostAutostatAttempts > 0 {
					if !invokedStart {
						statusLinePrinter.Print("Attempting to start Elsehost daemon...")
						startMain(nil, nil)
						invokedStart = true
					}
					time.Sleep(autostartWaitInterval)
					remainingPostAutostatAttempts--
					continue
				}

				// Otherwise just fail due to the timeout.
				return nil, errors.New("connection timed out (is the daemon running?)")
			}

			// If we failed for any other reason, then bail.
			return nil, err
		}

		// Print a notice if we started the daemon.
		if invokedStart {
			statusLinePrinter.Clear()
			statusLinePrinter.Print("Started Elsehost daemon in background (terminate with \"eh daemon stop\")")
		}

		// We've successfully dialed, so break out of the dialing loop.
		break
	}

	// If requested, verify that the daemon version matches the current process'
	// version.
	if enforceVersionMatch {
		daemonService := daemonsvc.NewDaemonClient(connection)
		version, err := daemonService.Version(context.Background(), &daemonsvc.VersionRequest{})
		if err != nil {
			connection.Close()
			return nil, fmt.Errorf("unable to query daemon version: %w", err)
		}
		versionMatch := version.Major == mutagen.VersionMajor &&
			version.Minor == mutagen.VersionMinor &&
			version.Patch == mutagen.VersionPatch &&
			version.Tag == mutagen.VersionTag
		if !versionMatch {
			if autostart && restartMismatched {
				daemonService.Terminate(context.Background(), &daemonsvc.TerminateRequest{})
				connection.Close()
				if err := waitForDaemonExit(endpoint); err != nil {
					return nil, err
				}
				return connect(autostart, enforceVersionMatch, false)
			}
			connection.Close()
			return nil, errors.New("client/daemon version mismatch (daemon restart recommended)")
		}
	}

	// Success.
	return connection, nil
}

// waitForDaemonExit waits until the daemon at endpoint has exited, or another
// one has replaced it (such as when the system restarts it). A daemon stops
// accepting connections before it closes its sessions, and holds the daemon
// lock until they're closed, so a new one can't start until then.
func waitForDaemonExit(endpoint string) error {
	deadline := time.Now().Add(restartWaitTimeout)
	stopped := false
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
		connection, err := ipc.DialContext(ctx, endpoint)
		cancel()
		if err == nil {
			connection.Close()
			if stopped {
				return nil
			}
		} else {
			stopped = true
			if lock, err := daemon.AcquireLock(); err == nil {
				lock.Release()
				return nil
			}
		}
		time.Sleep(autostartWaitInterval)
	}
	return errors.New("a daemon from another version is running and didn't stop (run \"eh daemon stop\")")
}
