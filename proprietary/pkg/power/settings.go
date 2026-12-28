// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package power turns servers on and off with commands that the developer
// sets for each one, by hand, around projects, or at a set time.
//
// The settings are the developer's own, on this computer. They're never read
// from a project, so a cloned repository can't choose what runs here.
package power

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rocketbyte/elsehost-cli/pkg/filesystem"
	"github.com/rocketbyte/elsehost-cli/pkg/filesystem/locking"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/remote"
)

const (
	// directoryName is Elsehost's folder for power settings and locks,
	// within its data folder.
	directoryName = "power"
	// settingsName is the settings file.
	settingsName = "servers.json"

	// DefaultWait is how long a server may take to turn on, unless its
	// settings say otherwise.
	DefaultWait = 3 * time.Minute
	minimumWait = 10 * time.Second
	maximumWait = 10 * time.Minute

	maximumCommandLength = 4096
)

// Settings are how a server is turned on and off, and when.
type Settings struct {
	// On and Off are shell commands that run on this computer.
	On  string `json:"on"`
	Off string `json:"off"`
	// AutoOn turns the server on when a project starts on it.
	AutoOn bool `json:"autoOn"`
	// AutoOff turns the server off when its last project stops.
	AutoOff bool `json:"autoOff"`
	// WaitSeconds is how long the server may take to turn on. Zero means
	// DefaultWait.
	WaitSeconds int `json:"waitSeconds,omitempty"`
	// Schedule turns the server on at a set time.
	Schedule *Schedule `json:"schedule,omitempty"`
}

// Wait returns how long the server may take to turn on.
func (s Settings) Wait() time.Duration {
	if s.WaitSeconds == 0 {
		return DefaultWait
	}
	return time.Duration(s.WaitSeconds) * time.Second
}

// Validate explains what's wrong with the settings, if anything.
func (s Settings) Validate() error {
	for _, command := range []string{s.On, s.Off} {
		if len(command) > maximumCommandLength || strings.ContainsFunc(command, unicode.IsControl) {
			return fmt.Errorf("a command must be a single line of up to %d characters; put longer ones in a script", maximumCommandLength)
		}
	}
	if s.On == "" && (s.AutoOn || s.Schedule != nil) {
		return errors.New("set the command that turns the server on first")
	}
	if s.Off == "" && s.AutoOff {
		return errors.New("set the command that turns the server off first")
	}
	if wait := s.Wait(); wait < minimumWait || wait > maximumWait {
		return fmt.Errorf("the time to wait must be between %s and %s", minimumWait, maximumWait)
	}
	if s.Schedule != nil {
		return s.Schedule.validate()
	}
	return nil
}

// ValidateServer refuses names that can't be a server to turn on and off.
func ValidateServer(server string) error {
	if remote.IsLocal(server) {
		return errors.New("this computer can't turn itself on and off; use a server")
	}
	if server == "" || len(server) > 255 || strings.HasPrefix(server, "-") ||
		strings.ContainsFunc(server, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return fmt.Errorf("%q isn't an SSH host", server)
	}
	return nil
}

// Event is the last time a server was turned on or off.
type Event struct {
	At time.Time `json:"at"`
	// Action is "on" or "off".
	Action string `json:"action"`
	// Trigger is what caused it.
	Trigger Trigger `json:"trigger"`
	// Error is why it failed, if it did.
	Error string `json:"error,omitempty"`
}

// Trigger is what turned a server on or off.
type Trigger string

const (
	// TriggerCommand is "eh power", in a terminal or from the app.
	TriggerCommand Trigger = "command"
	// TriggerProject is a project that started or stopped.
	TriggerProject Trigger = "project"
	// TriggerSchedule is the server's schedule.
	TriggerSchedule Trigger = "schedule"
)

// Server is a server's settings and what last happened with them.
type Server struct {
	Settings
	Last *Event `json:"last,omitempty"`
}

// Load returns every server's settings, by server.
func Load() (map[string]Server, error) {
	directory, err := filesystem.Mutagen(false, directoryName)
	if err != nil {
		return nil, err
	}
	servers := make(map[string]Server)
	content, err := os.ReadFile(filepath.Join(directory, settingsName))
	if errors.Is(err, fs.ErrNotExist) {
		return servers, nil
	} else if err != nil {
		return nil, fmt.Errorf("unable to read power settings: %w", err)
	}
	if err := json.Unmarshal(content, &servers); err != nil {
		return nil, fmt.Errorf("unable to read power settings: %w", err)
	}
	return servers, nil
}

// Set changes a server's settings. Changes made at the same time, such as by
// the app and a terminal, don't undo each other.
func Set(server string, change func(*Settings) error) (Settings, error) {
	if err := ValidateServer(server); err != nil {
		return Settings{}, err
	}
	var result Settings
	err := update(func(servers map[string]Server) error {
		entry := servers[server]
		if err := change(&entry.Settings); err != nil {
			return err
		}
		if err := entry.Validate(); err != nil {
			return err
		}
		servers[server], result = entry, entry.Settings
		return nil
	})
	return result, err
}

// Unset forgets a server's settings, and reports whether it had any.
func Unset(server string) (bool, error) {
	var had bool
	err := update(func(servers map[string]Server) error {
		_, had = servers[server]
		delete(servers, server)
		return nil
	})
	return had, err
}

// record remembers what last happened with a server that has settings.
func record(server string, event Event) error {
	return update(func(servers map[string]Server) error {
		if entry, ok := servers[server]; ok {
			entry.Last = &event
			servers[server] = entry
		}
		return nil
	})
}

// updating keeps this process's own changes apart: file locks only do that
// between processes.
var updating sync.Mutex

// update changes the settings file while holding its lock. The file is
// replaced as a whole, so it can be read without the lock.
func update(change func(map[string]Server) error) error {
	updating.Lock()
	defer updating.Unlock()
	directory, err := filesystem.Mutagen(true, directoryName)
	if err != nil {
		return err
	}
	locker, err := locking.NewLocker(filepath.Join(directory, "servers.lock"), 0600)
	if err != nil {
		return fmt.Errorf("unable to lock power settings: %w", err)
	}
	defer locker.Close()
	if err := locker.Lock(true); err != nil {
		return fmt.Errorf("unable to lock power settings: %w", err)
	}
	defer locker.Unlock()

	servers, err := Load()
	if err != nil {
		return err
	}
	if err := change(servers); err != nil {
		return err
	}
	content, err := json.MarshalIndent(servers, "", "  ")
	if err != nil {
		return err
	}
	// Temporary files are created readable only by their user.
	temporary, err := os.CreateTemp(directory, "."+settingsName+".*.tmp")
	if err != nil {
		return fmt.Errorf("unable to save power settings: %w", err)
	}
	defer os.Remove(temporary.Name())
	_, err = temporary.Write(append(content, '\n'))
	if err = errors.Join(err, temporary.Close()); err == nil {
		err = os.Rename(temporary.Name(), filepath.Join(directory, settingsName))
	}
	if err != nil {
		return fmt.Errorf("unable to save power settings: %w", err)
	}
	return nil
}
