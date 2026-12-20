package naming

import (
	"bytes"
	"strings"
	"testing"
)

// TestInvokedName checks how the name the CLI was run as is read.
func TestInvokedName(t *testing.T) {
	for argument, expected := range map[string]string{
		"eh":                               "eh",
		"/usr/local/bin/elsehost":          "elsehost",
		"/home/me/.local/bin/offload":      "offload",
		`C:\Programs\elsehost\offload.exe`: "offload",
		"EH.EXE":                           "eh",
	} {
		if name := InvokedName(argument); name != expected {
			t.Errorf("%s: got %q, expected %q", argument, name, expected)
		}
	}
}

// TestNoteLegacyName checks that only offload in a terminal gets the note.
func TestNoteLegacyName(t *testing.T) {
	cases := []struct {
		name     string
		terminal bool
		noted    bool
	}{
		{"offload", true, true},
		{"offload", false, false},
		{"eh", true, false},
		{"elsehost", true, false},
	}
	for _, c := range cases {
		var out bytes.Buffer
		NoteLegacyName(c.name, c.terminal, &out)
		if noted := strings.Contains(out.String(), "now eh"); noted != c.noted {
			t.Errorf("%s, terminal %v: noted %v, expected %v (%q)", c.name, c.terminal, noted, c.noted, out.String())
		}
	}
}
