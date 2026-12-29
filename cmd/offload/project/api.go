package project

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rocketbyte/elsehost-cli/cmd/offload/daemon"
	"github.com/rocketbyte/elsehost-cli/cmd/offload/forward"
	"github.com/rocketbyte/elsehost-cli/cmd/offload/sync"
	"github.com/rocketbyte/elsehost-cli/pkg/filesystem/locking"
	"github.com/rocketbyte/elsehost-cli/pkg/forwarding"
	"github.com/rocketbyte/elsehost-cli/pkg/grpcutil"
	"github.com/rocketbyte/elsehost-cli/pkg/identifier"
	"github.com/rocketbyte/elsehost-cli/pkg/project"
	"github.com/rocketbyte/elsehost-cli/pkg/selection"
	forwardingsvc "github.com/rocketbyte/elsehost-cli/pkg/service/forwarding"
	synchronizationsvc "github.com/rocketbyte/elsehost-cli/pkg/service/synchronization"
	"github.com/rocketbyte/elsehost-cli/pkg/url"
)

// Start starts the project defined by projectFile, exactly as "offload project
// start" does. An empty projectFile means the default project file in the
// current directory. It exists so that other commands can reuse the project
// lifecycle without duplicating it.
func Start(projectFile string) error {
	startConfiguration.projectFile = projectFile
	return startMain(nil, nil)
}

// Terminate terminates the project defined by projectFile, exactly as
// "offload project terminate" does. An empty projectFile means the default
// project file in the current directory.
func Terminate(projectFile string) error {
	terminateConfiguration.projectFile = projectFile
	return terminateMain(nil, nil)
}

// Flush flushes the synchronization sessions of the project defined by
// projectFile and waits for them to finish, exactly as "offload project
// flush" does.
func Flush(projectFile string) error {
	flushConfiguration.projectFile = projectFile
	flushConfiguration.skipWait = false
	return flushMain(nil, nil)
}

// runningIdentifier returns the identifier of the running project defined by
// projectFile, which its sessions are labeled with.
func runningIdentifier(projectFile string) (string, error) {
	locker, err := locking.NewLocker(projectFile+project.LockFileExtension, 0600)
	if err != nil {
		return "", fmt.Errorf("unable to open project lock: %w", err)
	}
	defer locker.Close()
	if err := locker.Lock(true); err != nil {
		return "", fmt.Errorf("unable to acquire project lock: %w", err)
	}
	defer locker.Unlock()
	buffer := &bytes.Buffer{}
	if _, err := buffer.ReadFrom(locker); err != nil {
		return "", fmt.Errorf("unable to read project lock: %w", err)
	}
	if !identifier.IsValid(buffer.String()) {
		return "", errors.New("the project isn't running")
	}
	return buffer.String(), nil
}

// Abandon ends the sessions of the running project defined by projectFile
// without its termination commands, for when they can't run. It then runs the
// post-termination commands that keep accepts, ignoring their failures.
func Abandon(projectFile string, keep func(command string) bool) error {
	projectIdentifier, err := runningIdentifier(projectFile)
	if err != nil {
		return err
	}
	if err := TerminateSessions(projectIdentifier); err != nil {
		return err
	}
	if configuration, err := project.LoadConfiguration(projectFile); err == nil {
		// Commands run from the project file's directory.
		if err := os.Chdir(filepath.Dir(projectFile)); err == nil {
			for _, command := range configuration.AfterTerminate {
				if keep(command) {
					fmt.Println(">", command)
					runInShell(command)
				}
			}
		}
	}
	if err := os.Remove(projectFile + project.LockFileExtension); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("unable to remove project lock: %w", err)
	}
	return nil
}

// TerminateSessions terminates the sessions labeled with a project identifier.
func TerminateSessions(projectIdentifier string) error {
	if !identifier.IsValid(projectIdentifier) {
		return errors.New("invalid project identifier")
	}
	daemonConnection, err := daemon.Connect(true, true)
	if err != nil {
		return fmt.Errorf("unable to connect to daemon: %w", err)
	}
	defer daemonConnection.Close()
	selection := &selection.Selection{LabelSelector: fmt.Sprintf("%s=%s", project.LabelKey, projectIdentifier)}
	if err := forward.TerminateWithSelection(daemonConnection, selection); err != nil {
		return fmt.Errorf("unable to terminate forwarding session(s): %w", err)
	}
	if err := sync.TerminateWithSelection(daemonConnection, selection); err != nil {
		return fmt.Errorf("unable to terminate synchronization session(s): %w", err)
	}
	return nil
}

// SynchronizationSessions returns the identifiers of the synchronization
// sessions of the running project defined by projectFile.
func SynchronizationSessions(ctx context.Context, projectFile string) ([]string, error) {
	projectIdentifier, err := runningIdentifier(projectFile)
	if err != nil {
		return nil, err
	}
	daemonConnection, err := daemon.Connect(true, true)
	if err != nil {
		return nil, fmt.Errorf("unable to connect to daemon: %w", err)
	}
	defer daemonConnection.Close()
	response, err := synchronizationsvc.NewSynchronizationClient(daemonConnection).List(ctx, &synchronizationsvc.ListRequest{
		Selection: &selection.Selection{LabelSelector: fmt.Sprintf("%s=%s", project.LabelKey, projectIdentifier)},
	})
	if err != nil {
		return nil, grpcutil.PeelAwayRPCErrorLayer(err)
	}
	var identifiers []string
	for _, state := range response.SessionStates {
		identifiers = append(identifiers, state.Session.Identifier)
	}
	return identifiers, nil
}

// AddForward creates a forwarding session that belongs to the running project
// defined by projectFile, so that terminating the project terminates it too.
// It's for forwards that can only be known once the project is running, such
// as ports that its services turn out to listen on.
func AddForward(projectFile, name, source, destination string) error {
	projectIdentifier, err := runningIdentifier(projectFile)
	if err != nil {
		return err
	}

	// Validate the session.
	if err := selection.EnsureNameValid(name); err != nil {
		return fmt.Errorf("invalid forwarding session name (%s): %w", name, err)
	}
	sourceURL, err := url.Parse(source, url.Kind_Forwarding, true)
	if err != nil {
		return fmt.Errorf("unable to parse forwarding source URL (%s): %w", source, err)
	}
	destinationURL, err := url.Parse(destination, url.Kind_Forwarding, false)
	if err != nil {
		return fmt.Errorf("unable to parse forwarding destination URL (%s): %w", destination, err)
	}

	// Create the session.
	daemonConnection, err := daemon.Connect(true, true)
	if err != nil {
		return fmt.Errorf("unable to connect to daemon: %w", err)
	}
	defer daemonConnection.Close()
	_, err = forward.CreateWithSpecification(daemonConnection, &forwardingsvc.CreationSpecification{
		Source:                   sourceURL,
		Destination:              destinationURL,
		Configuration:            &forwarding.Configuration{},
		ConfigurationSource:      &forwarding.Configuration{},
		ConfigurationDestination: &forwarding.Configuration{},
		Name:                     name,
		Labels:                   map[string]string{project.LabelKey: projectIdentifier},
	})
	if err != nil {
		return fmt.Errorf("unable to create forwarding session (%s): %w", name, err)
	}
	return nil
}
