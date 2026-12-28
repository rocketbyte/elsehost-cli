// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package power

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rocketbyte/elsehost-cli/pkg/filesystem"
	"github.com/rocketbyte/elsehost-cli/pkg/filesystem/locking"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/autoconfig"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/remote"
)

const (
	// probeTimeout is how long a server has to answer over SSH. Going
	// through a tunnel takes a few seconds.
	probeTimeout = 15 * time.Second
	// dockerWait is how long Docker may take to start once the server
	// answers.
	dockerWait = time.Minute
	// offCommandTimeout is how long the turn-off command may take.
	offCommandTimeout = time.Minute
	// offWait is how long the server may keep answering afterwards.
	offWait = time.Minute
)

// pollInterval is how long to wait between checks of a server that's turning
// on or off. Tests shorten it.
var pollInterval = 2 * time.Second

// State is whether a server is on.
type State string

const (
	// StateOn is a server that answers over SSH.
	StateOn State = "on"
	// StateOff is a server that doesn't answer.
	StateOff State = "off"
)

// InUseError says that a server wasn't turned off because it's in use.
type InUseError struct {
	Server string
	// By names what uses it.
	By []string
}

// Error implements error.
func (e *InUseError) Error() string {
	return fmt.Sprintf("%s is in use by %s", e.Server, strings.Join(e.By, ", "))
}

// Controller turns servers on and off.
type Controller struct {
	// Syncs names the folders that this computer keeps in sync with a
	// server, which count as use.
	Syncs func(ctx context.Context, server string) ([]string, error)
	// Progress reports each step, for people to follow.
	Progress func(message string)
}

func (c *Controller) progress(format string, arguments ...any) {
	if c.Progress != nil {
		c.Progress(fmt.Sprintf(format, arguments...))
	}
}

// Probe reports whether a server is on. The error says why a server that's
// on can't be used, such as a refused login.
func Probe(ctx context.Context, server string) (State, error) {
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	_, err := remote.Run(probeCtx, server, "exit 0\n")
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err == nil {
		return StateOn, nil
	}
	if remote.Unreachable(err) {
		return StateOff, nil
	}
	description, fix := remote.Explain(server, err)
	return StateOn, errors.New(strings.TrimSpace(description + " " + fix))
}

// TurnOn turns a server on, unless it already is, and waits until projects
// can run on it. It reports whether it turned it on.
func (c *Controller) TurnOn(ctx context.Context, server string, trigger Trigger) (bool, error) {
	settings, unlock, err := c.begin(ctx, server)
	if err != nil {
		return false, err
	}
	defer unlock()
	state, err := Probe(ctx, server)
	if err != nil || state == StateOn {
		return false, err
	}
	if settings.On == "" {
		return false, fmt.Errorf("%s is off, and there's no command to turn it on; set it with \"eh power set %s --on <command>\"", server, server)
	}
	c.progress("%s is off. Turning it on...", server)
	started := time.Now()
	err = c.turnOn(ctx, server, settings)
	recordEvent(server, "on", trigger, err)
	if err != nil {
		return false, err
	}
	c.progress("%s is on (after %s).", server, time.Since(started).Round(time.Second))
	return true, nil
}

func (c *Controller) turnOn(ctx context.Context, server string, settings Settings) error {
	waitCtx, cancel := context.WithTimeout(ctx, settings.Wait())
	defer cancel()
	if err := runCommand(waitCtx, server, settings.On); err != nil {
		return fmt.Errorf("unable to turn on %s: %w", server, err)
	}
	// A server that's booting can refuse logins for a moment, so only its
	// last answer counts.
	var problem error
	for {
		state, err := Probe(waitCtx, server)
		if waitCtx.Err() != nil {
			break
		}
		if state == StateOn && err == nil {
			c.waitForDocker(waitCtx, server)
			return ctx.Err()
		}
		problem = err
		if !pause(waitCtx) {
			break
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if problem != nil {
		return fmt.Errorf("%s turned on, but can't be used: %w", server, problem)
	}
	return fmt.Errorf("%s didn't answer within %s of running its turn-on command", server, settings.Wait())
}

// dockerScript prints "starting" while Docker is installed but doesn't
// answer yet. Being refused by Docker is an answer, which the checks before
// starting a project explain.
const dockerScript = `command -v docker >/dev/null 2>&1 || exit 0
problem=$(docker version --format '{{.Server.Version}}' 2>&1 >/dev/null) && exit 0
case $problem in *"permission denied"*) ;; *) echo starting ;; esac
`

// waitForDocker waits a while for Docker to start. A server whose Docker
// doesn't start is on all the same.
func (c *Controller) waitForDocker(ctx context.Context, server string) {
	ctx, cancel := context.WithTimeout(ctx, dockerWait)
	defer cancel()
	for {
		result, err := remote.Run(ctx, server, dockerScript)
		if err == nil && strings.TrimSpace(result.Output) == "" {
			return
		}
		if !pause(ctx) {
			c.progress("Docker on %s doesn't answer yet.", server)
			return
		}
	}
}

// TurnOff turns a server off, unless it already is, and waits until it stops
// answering. It returns an InUseError if the server is in use, unless
// force is set. It reports whether it turned it off.
func (c *Controller) TurnOff(ctx context.Context, server string, trigger Trigger, force bool) (bool, error) {
	settings, unlock, err := c.begin(ctx, server)
	if err != nil {
		return false, err
	}
	defer unlock()
	if settings.Off == "" {
		return false, fmt.Errorf("there's no command to turn %s off; set it with \"eh power set %s --off <command>\"", server, server)
	}
	state, err := Probe(ctx, server)
	if ctx.Err() != nil || state == StateOff {
		return false, ctx.Err()
	}
	if !force {
		if err != nil {
			return false, fmt.Errorf("unable to tell whether %s is in use, so it stays on: %w", server, err)
		}
		users, err := c.users(ctx, server)
		if err != nil {
			return false, fmt.Errorf("unable to tell whether %s is in use, so it stays on: %w", server, err)
		}
		if len(users) > 0 {
			return false, &InUseError{Server: server, By: users}
		}
	}
	c.progress("Turning off %s...", server)
	err = turnOff(ctx, server, settings.Off)
	recordEvent(server, "off", trigger, err)
	if err != nil {
		return false, err
	}
	c.progress("%s is off.", server)
	return true, nil
}

// turnOff runs the turn-off command and waits for the server to go away.
// Turning off a server over SSH cuts the connection, so the command can fail
// even though it worked: whether the server went away is what counts.
func turnOff(ctx context.Context, server, command string) error {
	commandCtx, cancel := context.WithTimeout(ctx, offCommandTimeout)
	commandErr := runCommand(commandCtx, server, command)
	cancel()
	wait := offWait
	if commandErr != nil {
		wait = offWait / 6
	}
	waitCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		state, _ := Probe(waitCtx, server)
		if state == StateOff {
			return nil
		}
		if !pause(waitCtx) {
			break
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if commandErr != nil {
		return fmt.Errorf("unable to turn off %s: %w", server, commandErr)
	}
	return fmt.Errorf("%s still answers %s after running its turn-off command", server, offWait)
}

// users names what uses a server: the projects that run there, started from
// any computer, and what this computer starts on it or syncs with it.
func (c *Controller) users(ctx context.Context, server string) ([]string, error) {
	users, err := Projects(ctx, server)
	if err != nil || len(users) > 0 {
		return users, err
	}
	if starting, err := reserved(server); err != nil {
		return nil, err
	} else if starting {
		return []string{"a project that's starting"}, nil
	}
	if c.Syncs == nil {
		return nil, nil
	}
	return c.Syncs(ctx, server)
}

// projectsScript lists the running Compose projects whose folder is in
// Elsehost's folder of projects, one per line.
var projectsScript = `set -e
command -v docker >/dev/null 2>&1 || exit 0
root="$HOME/` + strings.TrimPrefix(autoconfig.DefaultRemoteRoot, "~/") + `"
physical=$(cd "$root" 2>/dev/null && pwd -P) || physical=$root
running=$(docker ps --filter label=com.docker.compose.project.working_dir --format '{{.Label "com.docker.compose.project"}} {{.Label "com.docker.compose.project.working_dir"}}')
printf '%s\n' "$running" | while read -r project folder; do
  case $folder in "$root"/*|"$physical"/*) printf '%s\n' "$project" ;; esac
done | sort -u
`

// Projects names the Elsehost projects that run on a server, started from
// any computer.
func Projects(ctx context.Context, server string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*probeTimeout)
	defer cancel()
	result, err := remote.Run(ctx, server, projectsScript)
	if err != nil {
		return nil, err
	}
	return strings.Fields(result.Output), nil
}

// begin loads a server's settings, and waits for its turn to turn it on or
// off. The returned function ends the turn.
func (c *Controller) begin(ctx context.Context, server string) (Settings, func(), error) {
	if err := ValidateServer(server); err != nil {
		return Settings{}, nil, err
	}
	path, err := lockPath(server, "turn")
	if err != nil {
		return Settings{}, nil, err
	}
	locker, err := locking.NewLocker(path, 0600)
	if err != nil {
		return Settings{}, nil, fmt.Errorf("unable to lock %s: %w", server, err)
	}
	for waiting := false; locker.Lock(false) != nil; waiting = true {
		if !waiting {
			c.progress("Waiting for %s, which is being turned on or off...", server)
		}
		if !pause(ctx) {
			locker.Close()
			return Settings{}, nil, ctx.Err()
		}
	}
	unlock := func() {
		locker.Unlock()
		locker.Close()
	}
	servers, err := Load()
	if err != nil {
		unlock()
		return Settings{}, nil, err
	}
	return servers[server].Settings, unlock, nil
}

// Reserve marks a server as in use by a project that's starting, which has
// nothing running there yet, until release is called or this process ends.
func Reserve(server string) (release func(), err error) {
	path, err := lockPath(server, "start-"+strconv.Itoa(os.Getpid()))
	if err != nil {
		return nil, err
	}
	locker, err := locking.NewLocker(path, 0600)
	if err != nil {
		return nil, fmt.Errorf("unable to reserve %s: %w", server, err)
	}
	if err := locker.Lock(false); err != nil {
		locker.Close()
		return nil, fmt.Errorf("unable to reserve %s: %w", server, err)
	}
	return func() {
		locker.Unlock()
		locker.Close()
		os.Remove(path)
	}, nil
}

// reserved reports whether a project is starting on a server, from this
// computer. The operating system releases the lock of a process that ended,
// so reservations left behind don't count.
func reserved(server string) (bool, error) {
	pattern, err := lockPath(server, "start-*")
	if err != nil {
		return false, err
	}
	paths, err := filepath.Glob(pattern)
	if err != nil {
		return false, err
	}
	for _, path := range paths {
		locker, err := locking.NewLocker(path, 0600)
		if err != nil {
			return false, err
		}
		held := locker.Lock(false) != nil
		if !held {
			locker.Unlock()
		}
		locker.Close()
		if held {
			return true, nil
		}
	}
	return false, nil
}

// lockPath returns the path of one of a server's locks. Names can contain
// characters that file names can't, so they're hashed.
func lockPath(server, purpose string) (string, error) {
	directory, err := filesystem.Mutagen(true, directoryName)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(server))
	return filepath.Join(directory, hex.EncodeToString(sum[:8])+"-"+purpose+".lock"), nil
}

// runCommand runs a power command on this computer.
func runCommand(ctx context.Context, server, command string) error {
	process := shell(ctx, command)
	// The name is passed beside the command, never inside it.
	process.Env = append(os.Environ(), "ELSEHOST_SERVER="+server)
	if home, err := os.UserHomeDir(); err == nil {
		process.Dir = home
	}
	var output bytes.Buffer
	process.Stdout, process.Stderr = &output, &output
	// What a command leaves in the background isn't waited for.
	process.WaitDelay = time.Second
	err := process.Run()
	if err == nil || errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	if ctx.Err() != nil {
		return errors.New("the command took too long")
	}
	if lines := strings.Split(strings.TrimSpace(output.String()), "\n"); lines[len(lines)-1] != "" {
		return fmt.Errorf("the command failed: %s", lines[len(lines)-1])
	}
	return fmt.Errorf("the command failed: %w", err)
}

// recordEvent remembers what happened. It's only shown to people, so not
// being able to write it changes nothing.
func recordEvent(server, action string, trigger Trigger, err error) {
	event := Event{At: time.Now(), Action: action, Trigger: trigger}
	if err != nil {
		event.Error = err.Error()
	}
	_ = record(server, event)
}

// pause waits for the next check, and reports whether there's time for one.
func pause(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(pollInterval):
		return true
	}
}
