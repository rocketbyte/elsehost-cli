// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package stops finishes stopping projects on servers that couldn't be reached
// when the project stopped. What's left to do is kept on this computer, and
// the daemon does it once the server answers.
package stops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rocketbyte/elsehost-cli/pkg/filesystem"
	"github.com/rocketbyte/elsehost-cli/pkg/filesystem/locking"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/remote"
)

const (
	// directoryName is the folder for pending stops, in the data folder.
	directoryName = "stops"
	lockName      = "stops.lock"
	// probeTimeout and runTimeout bound asking whether the server answers,
	// and stopping the project there.
	probeTimeout = 30 * time.Second
	runTimeout   = 5 * time.Minute
	// keepFor is how long a server may stay away before its stops are
	// dropped, so that one that's gone for good isn't asked forever.
	keepFor = 30 * 24 * time.Hour
)

// Stop is what's left to do on a server to stop a project.
type Stop struct {
	Server string `json:"server"`
	// Project is the Compose project's name.
	Project string `json:"project"`
	// Requested is when the project was stopped.
	Requested time.Time `json:"requested"`
	// Script stops it, and deletes what it leaves behind.
	Script string `json:"script"`
}

// projectPattern matches valid Compose project names.
var projectPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// script returns what runs on the server: nothing if the project was started
// again since, such as from another computer.
func (s *Stop) script() string {
	return fmt.Sprintf(`created=$(docker ps -aq --filter 'label=com.docker.compose.project=%s') || exit 1
if [ -n "$created" ]; then
  newest=$(docker inspect --format '{{.Created}}' $created | sort | tail -n 1) || exit 1
  latest=$(printf '%%s\n%%s\n' "$newest" '%s' | sort | tail -n 1)
  if [ "$latest" = "$newest" ]; then exit 0; fi
fi
%s`, s.Project, s.Requested.UTC().Format("2006-01-02T15:04:05.000000000Z"), s.Script)
}

// path returns the file that keeps the stop of a project on a server.
func path(server, project string) (string, error) {
	directory, err := filesystem.Mutagen(true, directoryName)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(server + "\x00" + project))
	return filepath.Join(directory, hex.EncodeToString(sum[:8])+".json"), nil
}

// changing keeps this process's own work apart: file locks only do that
// between processes.
var changing sync.Mutex

// locked runs work while no other process adds, forgets, or runs a stop.
func locked(work func() error) error {
	changing.Lock()
	defer changing.Unlock()
	directory, err := filesystem.Mutagen(true, directoryName)
	if err != nil {
		return err
	}
	locker, err := locking.NewLocker(filepath.Join(directory, lockName), 0600)
	if err != nil {
		return err
	}
	defer locker.Close()
	if err := locker.Lock(true); err != nil {
		return err
	}
	defer locker.Unlock()
	return work()
}

// Add keeps a stop to finish later.
func Add(stop Stop) error {
	if !projectPattern.MatchString(stop.Project) {
		return fmt.Errorf("invalid project name %q", stop.Project)
	}
	content, err := json.Marshal(stop)
	if err != nil {
		return err
	}
	target, err := path(stop.Server, stop.Project)
	if err != nil {
		return err
	}
	return locked(func() error {
		if err := os.WriteFile(target+".new", content, 0600); err != nil {
			return err
		}
		return os.Rename(target+".new", target)
	})
}

// Forget drops the pending stop of a project that starts again. If it's being
// stopped right now, it waits until that's done.
func Forget(server, project string) error {
	target, err := path(server, project)
	if err != nil {
		return err
	}
	if _, err := os.Stat(target); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return locked(func() error {
		if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
}

// Finish runs the pending stops that only accepts (or all, if it's nil) and
// whose servers answer. It reports each one that
// finished, and each that failed on a server that answered, which stays
// pending. Servers that don't answer are left for later.
func Finish(ctx context.Context, only func(stop Stop) bool, report func(stop Stop, err error)) {
	directory, err := filesystem.Mutagen(false, directoryName)
	if err != nil {
		return
	}
	files, _ := filepath.Glob(filepath.Join(directory, "*.json"))
	answers := map[string]bool{}
	for _, file := range files {
		stop, err := read(file)
		if err != nil || only != nil && !only(*stop) {
			continue
		}
		if time.Since(stop.Requested) > keepFor {
			if err := Forget(stop.Server, stop.Project); err == nil {
				report(*stop, errors.New("gave up, since the server hasn't answered in 30 days"))
			}
			continue
		}
		answered, asked := answers[stop.Server]
		if !asked {
			probe, cancel := context.WithTimeout(ctx, probeTimeout)
			_, err := remote.Run(probe, stop.Server, "exit 0\n")
			cancel()
			answered = err == nil
			answers[stop.Server] = answered
		}
		if !answered || ctx.Err() != nil {
			continue
		}
		done := false
		err = locked(func() error {
			// It may have been forgotten or replaced meanwhile.
			current, err := read(file)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			} else if err != nil {
				return err
			}
			stop = current
			run, cancel := context.WithTimeout(ctx, runTimeout)
			defer cancel()
			if _, err := remote.Run(run, stop.Server, stop.script()); err != nil {
				return err
			}
			done = true
			return os.Remove(file)
		})
		if done || err != nil {
			report(*stop, err)
		}
	}
}

// read reads a pending stop.
func read(file string) (*Stop, error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	stop := &Stop{}
	if err := json.Unmarshal(content, stop); err != nil {
		return nil, err
	}
	if stop.Server == "" || strings.HasPrefix(stop.Server, "-") || !projectPattern.MatchString(stop.Project) {
		return nil, errors.New("invalid pending stop")
	}
	return stop, nil
}
