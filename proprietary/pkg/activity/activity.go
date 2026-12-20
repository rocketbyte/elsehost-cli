// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package activity records what project commands (up, down, start, stop,
// remove) print, in the project's activity log. Every client that shows a
// project, such as the desktop app, reads the same log, so a project started
// in a terminal shows its output in the app and the other way around, and
// the history survives restarts.
//
// The log is JSON Lines: one Entry per line, appended. Readers follow it by
// remembering how many bytes they've read; when the file shrinks, it was
// rotated and is read again from the start.
package activity

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/rocketbyte/offload-runtime/pkg/naming"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

const (
	// ClientEnvironmentVariable names the program that ran a command, such
	// as "Elsehost". Commands run from a terminal don't set it.
	ClientEnvironmentVariable = "OFFLOAD_CLIENT"

	// maximumSize is the size past which the log is rotated when a command
	// starts. One previous log is kept, with rotatedSuffix.
	maximumSize = 1 << 20
	// rotatedSuffix is appended to the previous log's name.
	rotatedSuffix = ".1"
	// maximumLine is the longest line recorded; longer ones are cut.
	maximumLine = 16 << 10
)

// Streams that an entry comes from.
const (
	StreamStdout = "stdout"
	StreamStderr = "stderr"
	// StreamSystem marks entries written by the recorder: a run's first
	// entry (the command) and its last (the outcome).
	StreamSystem = "system"
)

// Outcomes of a run, set on its last entry.
const (
	OutcomeSucceeded = "succeeded"
	OutcomeFailed    = "failed"
)

// Entry is one line of the activity log.
type Entry struct {
	// At is when the line was printed.
	At time.Time `json:"at"`
	// Run identifies the command run that printed it.
	Run string `json:"run"`
	// Command is the command, such as "up".
	Command string `json:"command"`
	// Client is the program that ran the command, or "" for a terminal.
	Client string `json:"client,omitempty"`
	// Stream is StreamStdout, StreamStderr, or StreamSystem.
	Stream string `json:"stream"`
	// Text is the line, without terminal escape sequences.
	Text string `json:"text"`
	// Outcome is set on a run's last entry.
	Outcome string `json:"outcome,omitempty"`
}

// Recorder records one command run.
type Recorder struct {
	// file is the open log.
	file *os.File
	// mutex serializes writes to file.
	mutex sync.Mutex
	// run, command, and client describe the run.
	run, command, client string
	// now returns the current time. Tests replace it.
	now func() time.Time
}

// Start opens the activity log at path, rotating it if it has grown too
// large, and records that command started with the given arguments.
func Start(path, command string, arguments []string) (*Recorder, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("unable to create activity log folder: %w", err)
	}
	if info, err := os.Stat(path); err == nil && info.Size() > maximumSize {
		if err := os.Rename(path, path+rotatedSuffix); err != nil {
			return nil, fmt.Errorf("unable to rotate activity log: %w", err)
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("unable to open activity log: %w", err)
	}
	recorder := &Recorder{
		file:    file,
		run:     strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + strconv.Itoa(os.Getpid()),
		command: command,
		client:  os.Getenv(ClientEnvironmentVariable),
		now:     time.Now,
	}
	recorder.write(StreamSystem, strings.TrimSpace(naming.Command+" "+command+" "+strings.Join(arguments, " ")), "")
	return recorder, nil
}

// write appends an entry. Errors are ignored: the activity log must never
// make a command fail.
func (r *Recorder) write(stream, text, outcome string) {
	entry := Entry{At: r.now().UTC(), Run: r.run, Command: r.command, Client: r.client, Stream: stream, Text: text, Outcome: outcome}
	data, err := json.Marshal(entry)
	if err != nil {
		return
	}
	r.mutex.Lock()
	defer r.mutex.Unlock()
	// One write per entry: appends of whole lines don't interleave with
	// another process appending at the same time.
	r.file.Write(append(data, '\n'))
}

// Finish records the run's outcome and closes the log.
func (r *Recorder) Finish(err error) {
	if err != nil {
		r.write(StreamSystem, "Failed: "+err.Error(), OutcomeFailed)
	} else {
		r.write(StreamSystem, "Done.", OutcomeSucceeded)
	}
	r.file.Close()
}

// Writer returns a writer whose lines are recorded from stream.
func (r *Recorder) Writer(stream string) io.WriteCloser {
	return &lineWriter{record: func(text string) { r.write(stream, text, "") }}
}

// Capture sends everything the process prints, including what child
// processes such as hooks print, through the recorder as well as to where
// it went before, until the returned function is called. It replaces the
// standard output and error files, color's writers, and the command's
// writers, because each is used for some of the output.
func (r *Recorder) Capture(command *cobra.Command) (restore func()) {
	stdout, stderr := os.Stdout, os.Stderr
	colorOutput, colorError := color.Output, color.Error
	root := command.Root()
	rootOut, rootErr := root.OutOrStdout(), root.ErrOrStderr()

	outReader, outWriter, err := os.Pipe()
	if err != nil {
		return func() {}
	}
	errReader, errWriter, err := os.Pipe()
	if err != nil {
		outReader.Close()
		outWriter.Close()
		return func() {}
	}

	var copying sync.WaitGroup
	tee := func(reader *os.File, destination io.Writer, stream string) {
		defer copying.Done()
		lines := r.Writer(stream)
		io.Copy(io.MultiWriter(destination, lines), reader)
		lines.Close()
		reader.Close()
	}
	copying.Add(2)
	// The original color writers translate escape sequences on Windows, and
	// pass everything else through.
	go tee(outReader, colorOutput, StreamStdout)
	go tee(errReader, colorError, StreamStderr)

	os.Stdout, os.Stderr = outWriter, errWriter
	color.Output, color.Error = outWriter, errWriter
	root.SetOut(outWriter)
	root.SetErr(errWriter)

	return func() {
		os.Stdout, os.Stderr = stdout, stderr
		color.Output, color.Error = colorOutput, colorError
		root.SetOut(rootOut)
		root.SetErr(rootErr)
		outWriter.Close()
		errWriter.Close()
		// A process started in the background by a hook can keep the pipes
		// open, so the copying never ends; don't wait for it forever.
		done := make(chan struct{})
		go func() { copying.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(captureDrainTimeout):
		}
	}
}

// captureDrainTimeout is how long restoring waits for captured output.
var captureDrainTimeout = 2 * time.Second

// escapes matches terminal escape sequences (colors and cursor movement).
var escapes = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[@-Z\\-_]`)

// clean turns raw terminal output into a recordable line. A status line
// redraws itself with carriage returns, so only its last version counts.
func clean(line []byte) string {
	line = bytes.TrimRight(line, "\r")
	if i := bytes.LastIndexByte(line, '\r'); i >= 0 {
		line = line[i+1:]
	}
	text := strings.TrimRight(escapes.ReplaceAllString(string(line), ""), " \t")
	if len(text) > maximumLine {
		text = text[:maximumLine] + "…"
	}
	return text
}

// lineWriter splits what's written to it into lines and records each one.
type lineWriter struct {
	record  func(string)
	pending []byte
}

// Write implements io.Writer.
func (w *lineWriter) Write(data []byte) (int, error) {
	w.pending = append(w.pending, data...)
	for {
		i := bytes.IndexByte(w.pending, '\n')
		if i < 0 {
			break
		}
		w.emit(w.pending[:i])
		w.pending = w.pending[i+1:]
	}
	// A line without an end that keeps growing is recorded in parts.
	if len(w.pending) > maximumLine {
		w.emit(w.pending)
		w.pending = nil
	}
	return len(data), nil
}

// emit records a line unless it's blank.
func (w *lineWriter) emit(line []byte) {
	if text := clean(line); strings.TrimSpace(text) != "" {
		w.record(text)
	}
}

// Close records any final line without an end.
func (w *lineWriter) Close() error {
	if len(w.pending) > 0 {
		w.emit(w.pending)
		w.pending = nil
	}
	return nil
}

// Read reads the entries in the log at path, oldest first, skipping lines
// that aren't entries. It's used by tests and by readers in Go.
func Read(path string) ([]Entry, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var entries []Entry
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		var entry Entry
		if json.Unmarshal(scanner.Bytes(), &entry) == nil && entry.Run != "" {
			entries = append(entries, entry)
		}
	}
	return entries, scanner.Err()
}
