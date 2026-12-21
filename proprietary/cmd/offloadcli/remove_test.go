// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/fatih/color"
)

// TestOutputOnStderrKeepsJSONClean sends progress that stopping a project
// prints (to standard output, and to color's copy of it) to standard error,
// so that "offload remove --json" prints only its document.
func TestOutputOnStderrKeepsJSONClean(t *testing.T) {
	stdoutRead, stdoutWrite, _ := os.Pipe()
	stderrRead, stderrWrite, _ := os.Pipe()
	stdout, stderr, colorOutput, colorError := os.Stdout, os.Stderr, color.Output, color.Error
	os.Stdout, os.Stderr, color.Output, color.Error = stdoutWrite, stderrWrite, stdoutWrite, stderrWrite
	err := withOutputOnStderr(func() error {
		fmt.Println("> hook")
		fmt.Fprint(color.Output, "Terminating session")
		return nil
	})
	fmt.Println("{}")
	os.Stdout, os.Stderr, color.Output, color.Error = stdout, stderr, colorOutput, colorError
	stdoutWrite.Close()
	stderrWrite.Close()
	printed, _ := io.ReadAll(stdoutRead)
	progress, _ := io.ReadAll(stderrRead)
	if err != nil || string(printed) != "{}\n" || string(progress) != "> hook\nTerminating session" {
		t.Errorf("stdout %q, stderr %q, error %v", printed, progress, err)
	}
}
