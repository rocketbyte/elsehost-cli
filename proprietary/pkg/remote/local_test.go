// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package remote

import (
	"bufio"
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRunLocal(t *testing.T) {
	if !LocalSupported() {
		t.Skip("this computer can't be a server on this platform")
	}
	result, err := Run(context.Background(), Local, "echo \"$PWD\"\necho done\n")
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	lines := strings.Split(strings.TrimSpace(result.Output), "\n")
	if len(lines) != 2 || lines[1] != "done" {
		t.Fatalf("unexpected output %q", result.Output)
	}
	if resolved, _ := os.Readlink(lines[0]); lines[0] != home && resolved != home {
		t.Errorf("script ran in %q, not the home folder %q", lines[0], home)
	}
}

func TestRunLocalFailure(t *testing.T) {
	if !LocalSupported() {
		t.Skip("this computer can't be a server on this platform")
	}
	_, err := Run(context.Background(), Local, "echo broken >&2\nexit 3\n")
	if err == nil || err.Error() != "broken" {
		t.Fatalf("expected the script's error output, got %v", err)
	}
}

func TestDialLocal(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		defer connection.Close()
		line, _ := bufio.NewReader(connection).ReadString('\n')
		connection.Write([]byte("echo " + line))
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := Dial(ctx, Local, listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	stream.Write([]byte("hello\n"))
	reply, _ := bufio.NewReader(stream).ReadString('\n')
	if reply != "echo hello\n" {
		t.Fatalf("unexpected reply %q", reply)
	}
}

func TestDialRejectsBadAddress(t *testing.T) {
	if _, err := Dial(context.Background(), "vps", "no-port"); err == nil {
		t.Fatal("expected an error for an address without a port")
	}
}
