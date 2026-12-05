// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package activity

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestClean(t *testing.T) {
	cases := map[string]string{
		"plain":                                 "plain",
		"\x1b[32m✓\x1b[0m Running on devbox":    "✓ Running on devbox",
		"Scanning...\rStaging...\rDone   ":      "Done",
		"windows line\r":                        "windows line",
		"\x1b]8;;https://x\x07link\x1b]8;;\x07": "link",
	}
	for input, expected := range cases {
		if actual := clean([]byte(input)); actual != expected {
			t.Errorf("clean(%q) = %q, want %q", input, actual, expected)
		}
	}
}

func TestLineWriterSplitsAndSkipsBlankLines(t *testing.T) {
	var lines []string
	writer := &lineWriter{record: func(text string) { lines = append(lines, text) }}
	fmt.Fprint(writer, "one\ntw")
	fmt.Fprint(writer, "o\n\n   \nthree")
	writer.Close()
	if strings.Join(lines, "|") != "one|two|three" {
		t.Fatalf("unexpected lines: %q", lines)
	}
}

func TestRecordsARun(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".offload", "activity.log")
	t.Setenv(ClientEnvironmentVariable, "Elsehost")
	recorder, err := Start(path, "up", []string{"devbox"})
	if err != nil {
		t.Fatal(err)
	}
	out := recorder.Writer(StreamStdout)
	fmt.Fprintln(out, "Starting...")
	out.Close()
	recorder.Finish(errors.New("the server is offline"))

	entries, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d: %+v", len(entries), entries)
	}
	if entries[0].Stream != StreamSystem || entries[0].Text != "offload up devbox" {
		t.Errorf("unexpected first entry: %+v", entries[0])
	}
	if entries[1].Text != "Starting..." || entries[1].Stream != StreamStdout {
		t.Errorf("unexpected output entry: %+v", entries[1])
	}
	last := entries[2]
	if last.Outcome != OutcomeFailed || last.Text != "Failed: the server is offline" {
		t.Errorf("unexpected last entry: %+v", last)
	}
	for _, entry := range entries {
		if entry.Run != entries[0].Run || entry.Command != "up" || entry.Client != "Elsehost" {
			t.Errorf("entry doesn't describe the run: %+v", entry)
		}
	}
}

func TestRotatesLargeLogs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "activity.log")
	if err := os.WriteFile(path, make([]byte, maximumSize+1), 0o644); err != nil {
		t.Fatal(err)
	}
	recorder, err := Start(path, "down", nil)
	if err != nil {
		t.Fatal(err)
	}
	recorder.Finish(nil)
	if info, err := os.Stat(path + rotatedSuffix); err != nil || info.Size() != maximumSize+1 {
		t.Fatalf("the previous log wasn't kept: %v", err)
	}
	if entries, _ := Read(path); len(entries) != 2 || entries[1].Outcome != OutcomeSucceeded {
		t.Fatalf("unexpected entries after rotation: %+v", entries)
	}
}

func TestCaptureTeesProcessOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "activity.log")
	recorder, err := Start(path, "down", nil)
	if err != nil {
		t.Fatal(err)
	}
	command := &cobra.Command{Use: "down"}
	restore := recorder.Capture(command)
	fmt.Println("from fmt")
	fmt.Fprintln(command.OutOrStdout(), "from the command")
	fmt.Fprintln(os.Stderr, "from stderr")
	restore()
	recorder.Finish(nil)

	entries, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, entry := range entries {
		seen[entry.Text] = entry.Stream
	}
	for text, stream := range map[string]string{"from fmt": StreamStdout, "from the command": StreamStdout, "from stderr": StreamStderr} {
		if seen[text] != stream {
			t.Errorf("%q wasn't recorded from %s: %+v", text, stream, entries)
		}
	}
}
