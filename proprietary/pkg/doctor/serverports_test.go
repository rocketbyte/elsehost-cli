// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package doctor

import (
	"os/exec"
	"reflect"
	"testing"
)

func TestParseServerPortUse(t *testing.T) {
	output := "L 0.0.0.0:22\nL 127.0.0.1:3000\nL [::1]:3000\nL *:8080\n" +
		"D shop\t127.0.0.1:3000->3000/tcp, [::1]:3000->3000/tcp, 5432/tcp\n" +
		"D \t0.0.0.0:9000->9000/tcp\n" + // not a Compose project
		"D blog\t0.0.0.0:4000-4002->4000-4002/tcp\r\n" +
		"D odd\t0.0.0.0:1-65535->1-65535/tcp\n" + // too large a range
		"garbage\n"
	use := parseServerPortUse(output)
	if want := map[uint16]bool{22: true, 3000: true, 8080: true}; !reflect.DeepEqual(use.Listening, want) {
		t.Errorf("listening %v", use.Listening)
	}
	if want := map[uint16]string{3000: "shop", 4000: "blog", 4001: "blog", 4002: "blog"}; !reflect.DeepEqual(use.Projects, want) {
		t.Errorf("projects %v", use.Projects)
	}
}

func TestPublishedPorts(t *testing.T) {
	cases := map[string][]uint16{
		"":                         nil,
		"5432/tcp":                 nil,
		":::8080->80/tcp":          {8080},
		"0.0.0.0:0->80/tcp":        nil,
		"0.0.0.0:3005-3000->1/tcp": nil,
		"127.0.0.1:x->80/tcp":      nil,
	}
	for column, want := range cases {
		if got := publishedPorts(column); !reflect.DeepEqual(got, want) {
			t.Errorf("publishedPorts(%q) = %v, want %v", column, got, want)
		}
	}
}

// TestServerPortUseScript runs the script under sh, so that a syntax error
// can't reach a server.
func TestServerPortUseScript(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	if output, err := exec.Command("sh", "-n", "-c", serverPortUseScript).CombinedOutput(); err != nil {
		t.Fatalf("script doesn't parse: %v\n%s", err, output)
	}
}
