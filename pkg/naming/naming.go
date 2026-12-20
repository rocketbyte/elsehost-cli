// Package naming holds the names the CLI is installed and run under.
package naming

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

const (
	// Command is the CLI's name, used in help and messages.
	Command = "eh"
	// LongCommand is the CLI's long name, installed next to eh.
	LongCommand = "elsehost"
	// LegacyCommand is the CLI's name from before it was called eh. It's
	// still installed, and works the same.
	LegacyCommand = "offload"
)

// InvokedName returns the name the CLI was run as, from its first argument,
// in lower case and without an .exe suffix.
func InvokedName(argument string) string {
	// The argument may use either kind of separator on Windows.
	argument = strings.ReplaceAll(argument, `\`, "/")
	return strings.TrimSuffix(strings.ToLower(filepath.Base(argument)), ".exe")
}

// NoteLegacyName tells someone who ran the CLI as offload in a terminal that
// it's now called eh. It prints nothing otherwise, so that scripts and
// programs parsing the output see no change.
func NoteLegacyName(name string, terminal bool, out io.Writer) {
	if name == LegacyCommand && terminal {
		fmt.Fprintf(out, "Note: %s is now %s (or %s). %s still works, for now.\n",
			LegacyCommand, Command, LongCommand, LegacyCommand)
	}
}

// Commands are the names the CLI is installed under, in the order to look
// for them.
var Commands = []string{Command, LongCommand, LegacyCommand}
