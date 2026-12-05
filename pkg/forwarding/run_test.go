package forwarding

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/rocketbyte/offload-runtime/pkg/logging"
	"github.com/rocketbyte/offload-runtime/pkg/state"
	urlpkg "github.com/rocketbyte/offload-runtime/pkg/url"
)

// testListener is a source endpoint that listens on a TCP address.
type testListener struct {
	listener net.Listener
}

func (l *testListener) TransportErrors() <-chan error { return nil }
func (l *testListener) Open() (net.Conn, error)       { return l.listener.Accept() }
func (l *testListener) Shutdown() error               { return l.listener.Close() }

// testRemote is a destination endpoint that dials a TCP address, standing in
// for a remote endpoint reached over a transport that can fail.
type testRemote struct {
	address   string
	transport chan error
	lock      sync.Mutex
	open      []net.Conn
	shutdown  bool
}

func (r *testRemote) TransportErrors() <-chan error { return r.transport }

func (r *testRemote) Open() (net.Conn, error) {
	r.lock.Lock()
	defer r.lock.Unlock()
	if r.shutdown {
		return nil, errors.New("shut down")
	}
	connection, err := net.Dial("tcp", r.address)
	if err == nil {
		r.open = append(r.open, connection)
	}
	return connection, err
}

// Shutdown closes the connections opened through the endpoint, as losing a
// transport does.
func (r *testRemote) Shutdown() error {
	r.lock.Lock()
	defer r.lock.Unlock()
	r.shutdown = true
	for _, connection := range r.open {
		connection.Close()
	}
	return nil
}

func (r *testRemote) isShutdown() bool {
	r.lock.Lock()
	defer r.lock.Unlock()
	return r.shutdown
}

// testHandler connects test endpoints, recording the destinations it
// connects.
type testHandler struct {
	source  *testListener
	address string
	lock    sync.Mutex
	remotes []*testRemote
}

func (h *testHandler) Connect(_ context.Context, _ *logging.Logger, _ *urlpkg.URL, _, _ string, _ Version, _ *Configuration, source bool) (Endpoint, error) {
	if source {
		return h.source, nil
	}
	h.lock.Lock()
	defer h.lock.Unlock()
	remote := &testRemote{address: h.address, transport: make(chan error, 1)}
	h.remotes = append(h.remotes, remote)
	return remote, nil
}

func (h *testHandler) remote(index int) *testRemote {
	h.lock.Lock()
	defer h.lock.Unlock()
	if index >= len(h.remotes) {
		return nil
	}
	return h.remotes[index]
}

func (h *testHandler) connected() int {
	h.lock.Lock()
	defer h.lock.Unlock()
	return len(h.remotes)
}

// echoServer answers each line with the same line.
func echoServer(t *testing.T) string {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				io.Copy(connection, connection)
				connection.Close()
			}()
		}
	}()
	return listener.Addr().String()
}

// echo sends a line through a connection and checks the answer.
func echo(t *testing.T, connection net.Conn, reader *bufio.Reader, line string) {
	t.Helper()
	connection.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := fmt.Fprintln(connection, line); err != nil {
		t.Fatalf("send %q: %v", line, err)
	}
	answer, err := reader.ReadString('\n')
	if err != nil || answer != line+"\n" {
		t.Fatalf("answer to %q: %q, %v", line, answer, err)
	}
}

// eventually waits for a condition.
func eventually(t *testing.T, what string, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if condition() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// TestRunKeepsListeningAcrossReconnects keeps the source listening while the
// destination reconnects, and replaces the destination on request while
// connections that use the old one keep working.
func TestRunKeepsListeningAcrossReconnects(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	handler := &testHandler{source: &testListener{listener}, address: echoServer(t)}
	previous, registered := ProtocolHandlers[urlpkg.Protocol_SSH]
	ProtocolHandlers[urlpkg.Protocol_SSH] = handler
	t.Cleanup(func() {
		if registered {
			ProtocolHandlers[urlpkg.Protocol_SSH] = previous
		} else {
			delete(ProtocolHandlers, urlpkg.Protocol_SSH)
		}
	})

	session := &Session{
		Identifier:  "test",
		Source:      &urlpkg.URL{Kind: urlpkg.Kind_Forwarding, Protocol: urlpkg.Protocol_SSH, Path: "tcp:127.0.0.1:0"},
		Destination: &urlpkg.URL{Kind: urlpkg.Kind_Forwarding, Protocol: urlpkg.Protocol_SSH, Host: "server", Path: "tcp:localhost:1"},
	}
	c := &controller{
		logger:                         logging.NewLogger(logging.LevelDisabled, io.Discard),
		stateLock:                      state.NewTrackingLock(state.NewTracker()),
		session:                        session,
		mergedSourceConfiguration:      &Configuration{},
		mergedDestinationConfiguration: &Configuration{},
		state:                          &State{Session: session, SourceState: &EndpointState{}, DestinationState: &EndpointState{}},
		reconnect:                      make(chan struct{}, 1),
		done:                           make(chan struct{}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	go c.run(ctx, nil, nil)
	defer func() {
		cancel()
		<-c.done
	}()
	address := listener.Addr().String()
	dial := func() (net.Conn, *bufio.Reader) {
		t.Helper()
		connection, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatalf("the listener isn't open: %v", err)
		}
		t.Cleanup(func() { connection.Close() })
		return connection, bufio.NewReader(connection)
	}

	first, firstReader := dial()
	echo(t, first, firstReader, "one")

	// The destination's transport fails: the listener stays open, and a new
	// connection is forwarded once the destination reconnects.
	handler.remote(0).transport <- errors.New("network changed")
	eventually(t, "the destination to be dropped", handler.remote(0).isShutdown)
	second, secondReader := dial()
	echo(t, second, secondReader, "two")
	if handler.connected() != 2 {
		t.Fatalf("connected %d destinations, want 2", handler.connected())
	}

	// A reconnect request connects a new destination for new connections,
	// while the connection through the old one keeps working.
	c.reconnect <- struct{}{}
	eventually(t, "a new destination", func() bool { return handler.connected() == 3 })
	third, thirdReader := dial()
	echo(t, third, thirdReader, "three")
	echo(t, second, secondReader, "still two")
	if handler.remote(1).isShutdown() {
		t.Fatal("the replaced destination was shut down while a connection used it")
	}

	// Once that connection closes, the replaced destination is shut down.
	second.Close()
	eventually(t, "the replaced destination to be shut down", handler.remote(1).isShutdown)
	if handler.remote(2).isShutdown() {
		t.Fatal("the current destination was shut down")
	}
	echo(t, third, thirdReader, "still three")
}

// TestReconnectDelay retries at once, then waits longer up to a limit.
func TestReconnectDelay(t *testing.T) {
	for failures, want := range []time.Duration{0, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, maximumReconnectDelay, maximumReconnectDelay} {
		if got := reconnectDelay(failures); got != want {
			t.Errorf("after %d failures: %v, want %v", failures, got, want)
		}
	}
}
