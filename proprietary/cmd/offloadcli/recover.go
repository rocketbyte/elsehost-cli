// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rocketbyte/elsehost-cli/cmd/offload/daemon"
	projectcmd "github.com/rocketbyte/elsehost-cli/cmd/offload/project"
	"github.com/rocketbyte/elsehost-cli/pkg/logging"
	"github.com/rocketbyte/elsehost-cli/pkg/project"
	"github.com/rocketbyte/elsehost-cli/pkg/selection"
	synchronizationsvc "github.com/rocketbyte/elsehost-cli/pkg/service/synchronization"
	"github.com/rocketbyte/elsehost-cli/pkg/synchronization"
	"github.com/rocketbyte/elsehost-cli/pkg/url"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/autoconfig"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/share"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/stack"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/stops"
)

const (
	// recoverInterval is how often the daemon looks for projects that ended
	// without "eh down".
	recoverInterval = 2 * time.Minute
	// lostChecks is how many checks in a row must find a project lost before
	// it's stopped, so that moving or restoring its folder doesn't stop it.
	lostChecks = 5
)

// recoverProjects finishes stops that a server's absence kept from finishing,
// and stops projects that can't be stopped anymore because their folder, or
// the file in it that says they run, is gone. It runs in the daemon.
func recoverProjects(ctx context.Context, logger *logging.Logger) {
	lost := map[string]int{}
	ticker := time.NewTicker(recoverInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		sessions, err := projectSyncs(ctx)
		if err == nil {
			found := map[string]int{}
			for identifier, session := range sessions {
				if !lostProject(session.Alpha.Path, identifier) {
					continue
				}
				if found[identifier] = lost[identifier] + 1; found[identifier] < lostChecks {
					continue
				}
				stop := func() error { return stopLost(identifier, session) }
				if startedAgain(identifier, sessions) {
					stop = func() error { return projectcmd.TerminateSessions(identifier) }
				}
				if err := stop(); err != nil {
					logger.Warn("Unable to stop the project that ran from", session.Alpha.Path+":", err)
				} else {
					logger.Info("Stopped the project that ran from", session.Alpha.Path+", which is gone")
				}
			}
			lost = found
		}
		stops.Finish(ctx, nil, func(stop stops.Stop, err error) {
			if err != nil {
				logger.Warn("Unable to stop", stop.Project, "on", stop.Server+":", err)
			} else {
				logger.Info("Stopped", stop.Project, "on", stop.Server)
			}
		})
	}
}

// projectSyncs returns the sync session of each project that Elsehost runs
// from a folder on this computer, by project identifier.
func projectSyncs(ctx context.Context) (map[string]*synchronization.Session, error) {
	connection, err := daemon.Connect(false, false)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	response, err := synchronizationsvc.NewSynchronizationClient(connection).List(ctx,
		&synchronizationsvc.ListRequest{Selection: &selection.Selection{All: true}})
	if err != nil {
		return nil, err
	}
	sessions := map[string]*synchronization.Session{}
	for _, state := range response.SessionStates {
		session := state.Session
		identifier := session.Labels[project.LabelKey]
		// Only projects in Elsehost's own server folder were started by
		// "eh up"; session files that people write are theirs to end.
		if identifier != "" && session.Alpha.Protocol == url.Protocol_Local && session.Beta.Protocol == url.Protocol_SSH &&
			path.Dir(session.Beta.Path) == autoconfig.DefaultRemoteRoot {
			sessions[identifier] = session
		}
	}
	return sessions, nil
}

// lostProject reports whether nothing in a folder says that the project with
// an identifier runs from it. When that can't be told, such as because its
// disk isn't mounted, the project isn't lost.
func lostProject(directory, identifier string) bool {
	if _, err := os.Stat(filepath.Dir(directory)); err != nil {
		return false
	}
	running, err := runningIn(directory)
	return err == nil && !slices.Contains(running, identifier)
}

// runningIn returns the identifiers of the projects that a folder's lock files
// say run from it.
func runningIn(directory string) ([]string, error) {
	var identifiers []string
	for _, file := range []string{stack.CurrentDir + "/session.yml", stack.LegacyDir + "/session.yml",
		"elsehost.yaml", "elsehost.yml", "offload.yml", "offload.yaml"} {
		content, err := os.ReadFile(filepath.Join(directory, filepath.FromSlash(file)) + project.LockFileExtension)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if identifier := strings.TrimSpace(string(content)); identifier != "" {
			identifiers = append(identifiers, identifier)
		}
	}
	return identifiers, nil
}

// startedAgain reports whether a lost project runs again in the same server
// folder, so that only its old connections must end.
func startedAgain(identifier string, sessions map[string]*synchronization.Session) bool {
	lost := sessions[identifier]
	if running, err := runningIn(lost.Alpha.Path); err != nil || len(running) > 0 {
		return true
	}
	for other, session := range sessions {
		if other != identifier && session.Beta.Path == lost.Beta.Path {
			return true
		}
	}
	return false
}

// stopLost ends a lost project's connections, and stops it on its server.
func stopLost(identifier string, session *synchronization.Session) error {
	server := sshDestination(session.Beta)
	name := path.Base(session.Beta.Path)
	unshare, err := share.CleanupCommand(name)
	if err != nil {
		return err
	}
	script := "(" + unshare + ") </dev/null\n" +
		// Compose stops the services in order, when it still can.
		"cd " + remoteDirectory(session.Beta.Path) + ` 2>/dev/null &&
for folder in ` + stack.CurrentDir + " " + stack.LegacyDir + `; do
  if [ -f "$folder/stop.sh" ]; then sh "$folder/stop.sh" </dev/null >/dev/null 2>&1; fi
done
cd "$HOME" || exit 1
rm -rf -- "$HOME"/` + shellQuote(stack.RegistryCredentialsDir(name)) + "\n" +
		stack.StopContainersScript(name, session.Beta.Path) + syncDataScript([]string{session.Identifier})
	if err := stops.Add(stops.Stop{Server: server, Project: name, Requested: time.Now(), Script: script}); err != nil {
		return err
	}
	return projectcmd.TerminateSessions(identifier)
}

// stopLostIn stops projects that ran from a folder and lost the file that says
// they run, without waiting for the daemon to notice. It returns how many it
// found.
func stopLostIn(ctx context.Context, directory string) (int, error) {
	sessions, err := projectSyncs(ctx)
	if err != nil {
		return 0, nil // Nothing runs without the daemon.
	}
	found := 0
	for identifier, session := range sessions {
		if !sameFolder(session.Alpha.Path, directory) || !lostProject(session.Alpha.Path, identifier) {
			continue
		}
		found++
		if startedAgain(identifier, sessions) {
			err = projectcmd.TerminateSessions(identifier)
		} else if err = stopLost(identifier, session); err == nil {
			name := path.Base(session.Beta.Path)
			stops.Finish(ctx, func(stop stops.Stop) bool { return stop.Project == name },
				func(_ stops.Stop, failure error) { err = failure })
		}
		if err != nil {
			return found, fmt.Errorf("unable to stop what still ran from this folder: %w", err)
		}
	}
	return found, nil
}

// sameFolder reports whether two paths lead to the same folder.
func sameFolder(first, second string) bool {
	a, err := os.Stat(first)
	if err != nil {
		return false
	}
	b, err := os.Stat(second)
	return err == nil && os.SameFile(a, b)
}

func init() {
	daemon.Background = append(daemon.Background, recoverProjects)
}
