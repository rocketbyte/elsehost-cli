// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	projectcmd "github.com/rocketbyte/elsehost-cli/cmd/offload/project"
	"github.com/rocketbyte/elsehost-cli/pkg/filesystem"
	"github.com/rocketbyte/elsehost-cli/pkg/identifier"
	"github.com/rocketbyte/elsehost-cli/pkg/mutagen"
	"github.com/rocketbyte/elsehost-cli/pkg/project"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/autoconfig"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/remote"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/stack"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/stops"
)

// syncDataTimeout bounds deleting what a stopped project left on the server,
// and asking whether a server answers.
const syncDataTimeout = 30 * time.Second

// stopProject stops the project that runs from folder, and deletes the data
// that its sync kept on the server. The daemon deletes this computer's.
func stopProject(ctx context.Context, folder *projectFolder, server string) error {
	// Only a running project's sessions can be listed.
	directory := folder.runningFolder()
	sessions, _ := projectcmd.SynchronizationSessions(ctx, folder.sessionFile())
	if err := projectcmd.Terminate(folder.sessionFile()); err != nil {
		if directory == "" || !unreachable(ctx, server) {
			return err
		}
		return stopLater(folder, server, directory, sessions)
	}
	// The project has stopped by now, and the server deletes old sync data
	// by itself, so a failure isn't worth reporting. Containers only remain
	// if the project's files were missing there.
	if script := sweepScript(directory) + syncDataScript(sessions); script != "" && server != "" && !remote.IsLocal(server) {
		ctx, cancel := context.WithTimeout(ctx, syncDataTimeout)
		defer cancel()
		remote.Run(ctx, server, script)
	}
	return nil
}

// runningFolder returns the folder on the server that the project runs from.
// Its file may have another name for the project by now, which could be the
// name of another project. It's "" if Elsehost didn't choose the folder.
func (f *projectFolder) runningFolder() string {
	summary, err := summarizeProjectFile(f.sessionFile())
	if f.kind != fileManifest || err != nil || path.Dir(summary.folder) != autoconfig.DefaultRemoteRoot {
		return ""
	}
	return summary.folder
}

// sweepScript returns a script that stops containers of the project that its
// own files couldn't.
func sweepScript(folder string) string {
	if folder == "" {
		return ""
	}
	return "(" + stack.StopContainersScript(path.Base(folder), folder) + ")\n"
}

// errStopsLater is returned when a project stopped on this computer, and its
// server couldn't be reached: the daemon finishes there.
var errStopsLater = errors.New("the server couldn't be reached")

// unreachable reports whether a server doesn't answer.
func unreachable(ctx context.Context, server string) bool {
	if server == "" || remote.IsLocal(server) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, syncDataTimeout)
	defer cancel()
	_, err := remote.Run(ctx, server, "exit 0\n")
	return err != nil && remote.Unreachable(err)
}

// stopLater closes a project's connections, and leaves stopping it on its
// server, which can't be reached, to the daemon.
func stopLater(folder *projectFolder, server, directory string, sessions []string) error {
	configuration, err := project.LoadConfiguration(folder.sessionFile())
	if err != nil {
		return err
	}
	if err := stops.Add(stops.Stop{
		Server: server, Project: path.Base(directory), Requested: time.Now(),
		Script: serverScript(server, append(slices.Clone(configuration.BeforeTerminate), configuration.AfterTerminate...)) +
			sweepScript(directory) + syncDataScript(sessions),
	}); err != nil {
		return fmt.Errorf("unable to remember to stop the project on %s: %w", server, err)
	}
	if err := projectcmd.Abandon(folder.sessionFile(), func(command string) bool {
		_, _, onServer := serverCommand(server, command)
		return !onServer
	}); err != nil {
		return err
	}
	return errStopsLater
}

// serverCommand returns what a session file's command runs on the server, if
// it does (see autoconfig's onServer), and whether its failure is ignored.
func serverCommand(server, command string) (script string, tolerant, ok bool) {
	rest, ok := strings.CutPrefix(command, "ssh "+server+` "`)
	if !ok {
		return "", false, false
	}
	script, rest, ok = strings.Cut(rest, `"`)
	return script, rest != "", ok
}

// serverScript returns a script with the commands that run on the server.
func serverScript(server string, commands []string) string {
	var script strings.Builder
	for _, command := range commands {
		if line, tolerant, ok := serverCommand(server, command); ok {
			// Commands don't read the script, which is standard input.
			script.WriteString("(" + line + ") </dev/null")
			if tolerant {
				script.WriteString(" || true\n")
			} else {
				script.WriteString(" || exit 1\n")
			}
		}
	}
	return script.String()
}

// syncDataScript returns a script that deletes what the server keeps for sync
// sessions that ended, or nothing if there are none.
func syncDataScript(sessions []string) string {
	directory := filesystem.MutagenDataDirectoryName
	if mutagen.DevelopmentModeEnabled {
		directory = filesystem.MutagenDataDirectoryDevelopmentName
	}
	var script strings.Builder
	for _, session := range sessions {
		// Identifiers have only letters, digits, and underscores.
		if identifier.IsValid(session) {
			script.WriteString("rm -rf -- " +
				directory + "/" + filesystem.MutagenSynchronizationCachesDirectoryName + "/" + session + "_beta " +
				directory + "/" + filesystem.MutagenSynchronizationStagingDirectoryName + "/" + session + "-beta\n")
		}
	}
	return script.String()
}
