// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/activity"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/stack"
)

// recorded wraps a project command so that what it prints is also recorded
// in the project's activity log (see package activity), for other clients
// such as the desktop app. Runs for which record returns false, such as dry
// runs and JSON output, aren't recorded. Recording never makes a command
// fail.
func recorded(run func(*cobra.Command, []string) error, record func() bool) func(*cobra.Command, []string) error {
	return func(command *cobra.Command, arguments []string) error {
		if !record() {
			return run(command, arguments)
		}
		folder, err := openWorkingProject()
		// A hand-maintained session-format project has no .offload folder
		// of its own, so nothing is added to it; nor is one added to a
		// folder that isn't a project, except by up, which sets it up.
		if err != nil || folder.kind == fileSession || (folder.kind == fileMissing && command.Name() != "up") {
			return run(command, arguments)
		}
		recorder, err := activity.Start(folder.path(stack.ActivityFile), command.Name(), commandArguments(command))
		if err != nil {
			return run(command, arguments)
		}
		restore := recorder.Capture(command)
		err = run(command, arguments)
		restore()
		recorder.Finish(err)
		return err
	}
}

// commandArguments returns the arguments and flags a command was given.
func commandArguments(command *cobra.Command) []string {
	var arguments []string
	command.Flags().Visit(func(flag *pflag.Flag) {
		arguments = append(arguments, "--"+flag.Name+"="+flag.Value.String())
	})
	return append(arguments, command.Flags().Args()...)
}

// always records every run.
func always() bool { return true }
