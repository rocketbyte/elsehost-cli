// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package remote runs small POSIX shell scripts on a server over SSH, using
// the same ssh command (and therefore the same ~/.ssh/config) as Offload's
// own SSH transport, and explains SSH failures in plain language.
package remote

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/rocketbyte/offload-runtime/pkg/ssh"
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

// Run executes script with sh on server. BatchMode makes SSH fail instead of
// prompting, which is exactly the condition Offload needs to work unattended.
func Run(ctx context.Context, server, script string) (*Result, error) {
	command, err := ssh.SSHCommand(ctx,
		"-o", "BatchMode=yes",
		ssh.ConnectTimeoutFlag(20),
		server,
		"sh", "-s",
	)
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
	result.Total = time.Since(start)
	result.Output = output.String()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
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
		return "The server rejected the login. Offload needs key-based login without a password prompt.",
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

// lastLine returns the last non-empty line of text.
func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
