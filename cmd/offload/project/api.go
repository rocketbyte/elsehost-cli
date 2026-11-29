package project

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/rocketbyte/offload-runtime/cmd/offload/daemon"
	"github.com/rocketbyte/offload-runtime/cmd/offload/forward"
	"github.com/rocketbyte/offload-runtime/pkg/filesystem/locking"
	"github.com/rocketbyte/offload-runtime/pkg/forwarding"
	"github.com/rocketbyte/offload-runtime/pkg/identifier"
	"github.com/rocketbyte/offload-runtime/pkg/project"
	"github.com/rocketbyte/offload-runtime/pkg/selection"
	forwardingsvc "github.com/rocketbyte/offload-runtime/pkg/service/forwarding"
	"github.com/rocketbyte/offload-runtime/pkg/url"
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

// AddForward creates a forwarding session that belongs to the running project
// defined by projectFile, so that terminating the project terminates it too.
// It's for forwards that can only be known once the project is running, such
// as ports that its services turn out to listen on.
func AddForward(projectFile, name, source, destination string) error {
	// Read the project identifier from the lock file.
	lockPath := projectFile + project.LockFileExtension
	locker, err := locking.NewLocker(lockPath, 0600)
	if err != nil {
		return fmt.Errorf("unable to open project lock: %w", err)
	}
	defer locker.Close()
	if err := locker.Lock(true); err != nil {
		return fmt.Errorf("unable to acquire project lock: %w", err)
	}
	defer locker.Unlock()
	buffer := &bytes.Buffer{}
	if _, err := buffer.ReadFrom(locker); err != nil {
		return fmt.Errorf("unable to read project lock: %w", err)
	}
	projectIdentifier := buffer.String()
	if !identifier.IsValid(projectIdentifier) {
		return errors.New("the project isn't running")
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
