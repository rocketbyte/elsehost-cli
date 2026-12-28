// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/rocketbyte/elsehost-cli/pkg/ssh"
)

// Dial opens a byte stream to a TCP address as the server sees it, such as
// a port published on the server's loopback interface. Over SSH it uses
// "ssh -W", so the server needs no tool beyond its SSH server (which must
// allow TCP forwarding); on this computer it's a plain connection.
//
// The stream ends when the context ends or the stream is closed.
func Dial(ctx context.Context, server, address string) (io.ReadWriteCloser, error) {
	return dial(ctx, server, address)
}

func dial(ctx context.Context, server, address string, flags ...string) (io.ReadWriteCloser, error) {
	if _, _, err := net.SplitHostPort(address); err != nil {
		return nil, fmt.Errorf("invalid address %q: %w", address, err)
	}
	if IsLocal(server) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "tcp", address)
	}
	arguments := append([]string{"-o", "BatchMode=yes", ssh.ConnectTimeoutFlag(20)}, flags...)
	command, err := ssh.SSHCommand(ctx, append(arguments, "-W", address, server)...)
	if err != nil {
		return nil, err
	}
	input, err := command.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("unable to redirect input: %w", err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		input.Close()
		return nil, fmt.Errorf("unable to redirect output: %w", err)
	}
	stderr := &tail{}
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		input.Close()
		return nil, &Error{Err: err}
	}
	return &stream{command: command, input: input, output: output, stderr: stderr}, nil
}

// stream is a byte stream through an ssh process.
type stream struct {
	command *exec.Cmd
	input   io.WriteCloser
	output  io.Reader
	stderr  *tail
	once    sync.Once
	err     error
}

// Read implements io.Reader. When ssh ends without output, such as when the
// server refuses to forward, the error carries its explanation.
func (s *stream) Read(buffer []byte) (int, error) {
	count, err := s.output.Read(buffer)
	if errors.Is(err, io.EOF) {
		if message := s.stderr.String(); message != "" {
			return count, &Error{Err: io.ErrUnexpectedEOF, Stderr: message}
		}
	}
	return count, err
}

// Write implements io.Writer.
func (s *stream) Write(buffer []byte) (int, error) {
	return s.input.Write(buffer)
}

// Close implements io.Closer: it closes ssh's input, waits briefly for it
// to exit on its own, and then ends it.
func (s *stream) Close() error {
	s.once.Do(func() {
		s.input.Close()
		done := make(chan error, 1)
		go func() { done <- s.command.Wait() }()
		select {
		case s.err = <-done:
		case <-time.After(2 * time.Second):
			s.command.Process.Kill()
			s.err = <-done
		}
	})
	return nil
}

// tail keeps the last line written to it, safely across goroutines.
type tail struct {
	mutex sync.Mutex
	text  strings.Builder
}

// Write implements io.Writer, keeping at most 4 KiB.
func (t *tail) Write(data []byte) (int, error) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if t.text.Len() < 4096 {
		t.text.Write(data)
	}
	return len(data), nil
}

// String returns the last non-empty line written.
func (t *tail) String() string {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if strings.TrimSpace(t.text.String()) == "" {
		return ""
	}
	return lastLine(t.text.String())
}
