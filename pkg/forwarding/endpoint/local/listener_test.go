package local

import (
	"net"
	"testing"

	"github.com/rocketbyte/elsehost-cli/pkg/forwarding"
)

// TestLazyListenerReportsTakenAddress opens a lazy listener only when asked to,
// and reports an address that's already in use.
func TestLazyListenerReportsTakenAddress(t *testing.T) {
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	listen := func() error {
		endpoint, err := NewListenerEndpoint(nil, forwarding.DefaultVersion, &forwarding.Configuration{}, "tcp", other.Addr().String(), true)
		if err != nil {
			t.Fatalf("a lazy listener was opened early: %v", err)
		}
		defer endpoint.Shutdown()
		return endpoint.(forwarding.LazyListener).Listen()
	}
	if err := listen(); err == nil {
		t.Error("listening on a taken address succeeded")
	}
	other.Close()
	if err := listen(); err != nil {
		t.Errorf("listening on a free address: %v", err)
	}
}
