// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package remote runs small POSIX shell scripts on a server over SSH, using
// the same ssh command (and therefore the same ~/.ssh/config) as Offload's
// own SSH transport, and explains SSH failures in plain language.
//
// The server named Local is this computer: scripts run in a local shell, so
// everything built on this package works the same way there without SSH.
package remote

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/rocketbyte/elsehost-cli/pkg/ssh"
)

// Error carries the standard error output of a failed SSH invocation.
type Error struct {
	// Err is the underlying error.
	Err error
	// Stderr is the last line of the command's standard error output.
	Stderr string
}

// Error implements error.
func (e *Error) Error() string {
	if e.Stderr != "" {
		return e.Stderr
	}
	return e.Err.Error()
}

// Unwrap supports errors.Is and errors.As.
func (e *Error) Unwrap() error {
	return e.Err
}

// Result is the output of a script run.
type Result struct {
	// Output is the script's standard output.
	Output string
	// FirstByte is how long it took until the script produced its first
	// output, which approximates connection setup time.
	FirstByte time.Duration
	// Total is how long the whole run took.
	Total time.Duration
}

// Local is the server name that means this computer.
const Local = "local"

// IsLocal indicates whether server is this computer.
func IsLocal(server string) bool {
	return server == Local
}

// LocalSupported indicates whether this computer can be a server: it needs
// a POSIX shell and Docker that runs Linux containers, which Offload
// supports on macOS and Linux.
func LocalSupported() bool {
	return runtime.GOOS != "windows"
}

// errLocalUnsupported explains why this computer can't be a server.
var errLocalUnsupported = errors.New("this computer can only run projects on macOS and Linux; on Windows, run them on a server")

// shellCommand returns the command that runs a script, read from standard
// input, on server. BatchMode makes SSH fail instead of prompting, which is
// exactly the condition Offload needs to work unattended. The flags are ssh's.
func shellCommand(ctx context.Context, server string, flags ...string) (*exec.Cmd, error) {
	if IsLocal(server) {
		if !LocalSupported() {
			return nil, errLocalUnsupported
		}
		command := exec.CommandContext(ctx, "/bin/sh", "-s")
		// Scripts start in the home folder, as they do over SSH.
		if home, err := os.UserHomeDir(); err == nil {
			command.Dir = home
		}
		return command, nil
	}
	arguments := append([]string{"-o", "BatchMode=yes", ssh.ConnectTimeoutFlag(20)}, flags...)
	return ssh.SSHCommand(ctx, append(arguments, server, "sh", "-s")...)
}

// Run executes script with sh on server.
func Run(ctx context.Context, server, script string) (*Result, error) {
	return run(ctx, server, script)
}

func run(ctx context.Context, server, script string, flags ...string) (*Result, error) {
	command, err := shellCommand(ctx, server, flags...)
	if err != nil {
		return nil, err
	}
	command.Stdin = strings.NewReader(script)
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("unable to capture output: %w", err)
	}
	var stderr strings.Builder
	command.Stderr = &stderr
	if len(flags) > 0 {
		// Older versions of ssh leave their error output open in the
		// connection that stays behind.
		command.WaitDelay = time.Second
	}

	start := time.Now()
	if err := command.Start(); err != nil {
		return nil, &Error{Err: err}
	}

	// Read output, recording when the first line arrives.
	result := &Result{}
	var output strings.Builder
	reader := bufio.NewReader(stdout)
	for {
		line, readErr := reader.ReadString('\n')
		if line != "" && result.FirstByte == 0 {
			result.FirstByte = time.Since(start)
		}
		output.WriteString(line)
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				err = readErr
			}
			break
		}
	}

	waitErr := command.Wait()
	if errors.Is(waitErr, exec.ErrWaitDelay) {
		waitErr = nil
	}
	result.Total = time.Since(start)
	result.Output = output.String()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		if IsLocal(server) {
			return nil, &Error{Err: ctx.Err(), Stderr: "timed out"}
		}
		return nil, &Error{Err: ctx.Err(), Stderr: "timed out connecting to the server"}
	}
	if waitErr != nil {
		return nil, &Error{Err: waitErr, Stderr: lastLine(stderr.String())}
	}
	if err != nil {
		return nil, &Error{Err: err}
	}
	return result, nil
}

// Explain turns an SSH failure into a description and a suggested fix.
func Explain(server string, err error) (string, string) {
	message := err.Error()
	if IsLocal(server) {
		if errors.Is(err, errLocalUnsupported) {
			return "This computer can't run projects: " + message + ".", ""
		}
		return "A command failed on this computer: " + message, "Check that Docker is installed and running."
	}
	var execErr *exec.Error
	if errors.As(err, &execErr) || strings.Contains(message, "unable to identify 'ssh' command") {
		return "The ssh command isn't installed on this computer.", "Install an OpenSSH client."
	}
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "host key verification failed"):
		return "The server's host key isn't trusted yet.",
			fmt.Sprintf("Run \"ssh %s\" once, check the fingerprint, and answer yes.", server)
	case strings.Contains(lower, "permission denied"):
		return "The server rejected the login. Elsehost needs key-based login without a password prompt.",
			fmt.Sprintf("Run \"ssh-copy-id %s\", or set IdentityFile for it in ~/.ssh/config.", server)
	case strings.Contains(lower, "could not resolve hostname"):
		return "The server name couldn't be resolved.",
			fmt.Sprintf("Add a \"Host %s\" entry with its HostName to ~/.ssh/config, or use its IP address.", server)
	case strings.Contains(lower, "timed out"), strings.Contains(lower, "connection refused"),
		strings.Contains(lower, "no route to host"), strings.Contains(lower, "network is unreachable"):
		return "The server couldn't be reached: " + message,
			"Check that the server is on and running an SSH server, and that this computer can reach it."
	default:
		return "SSH failed: " + message, fmt.Sprintf("Check that \"ssh %s true\" works without prompts.", server)
	}
}

// Unreachable reports whether an error from Run means that nothing answered
// at the server, such as because it's off. A server that answers and refuses
// the login, or whose host key isn't trusted, is reachable.
func Unreachable(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	// ssh exits with 255 for its own failures, and otherwise with the
	// script's status.
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 255 {
		return false
	}
	message := strings.ToLower(err.Error())
	return !strings.Contains(message, "permission denied") && !strings.Contains(message, "host key verification failed")
}

// lastLine returns the last non-empty line of text.
func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
