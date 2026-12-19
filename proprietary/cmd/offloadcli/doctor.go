// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/doctor"
)

// doctorMain is the entry point for the doctor command.
func doctorMain(command *cobra.Command, arguments []string) error {
	out := command.OutOrStdout()
	if doctorConfiguration.json {
		command.SilenceErrors = true
	}
	fail := func(err error) error {
		if doctorConfiguration.json {
			return jsonFailure(out, err)
		}
		return err
	}
	options := doctor.Options{}
	if len(arguments) == 1 {
		options.Server = arguments[0]
	}

	// If there's a project here, check its ports too, and default to its
	// server. Manifests are described by the session file generated on
	// their last run. A running project holds its own ports, so skip them
	// then.
	folder, err := openWorkingProject()
	if err != nil {
		return fail(err)
	}
	if exists, _ := fileExists(folder.sessionFile()); exists && !doctorConfiguration.hostOnly {
		summary, err := summarizeProjectFile(folder.sessionFile())
		if err != nil {
			return fail(err)
		}
		if options.Server == "" {
			options.Server = summary.server
		}
		if options.Server == summary.server && !folder.running() {
			options.LocalPorts, options.RemotePorts = summary.localPorts(), summary.remotePorts()
		}
	}
	if options.Server == "" {
		return fail(errors.New("specify the server to check, for example: offload doctor devbox"))
	}

	if doctorConfiguration.json {
		report := doctor.Run(context.Background(), options)
		if err := writeJSON(out, toJSONReport(options.Server, report)); err != nil {
			return err
		}
		if report.HasErrors() {
			return errSilent
		}
		return nil
	}

	fmt.Fprintf(out, "Checking %s...\n", serverName(options.Server))
	report := doctor.Run(context.Background(), options)
	printReport(out, report)
	if report.HasErrors() {
		return errors.New("some checks failed")
	}
	fmt.Fprintf(out, "\n%s Ready.\n", okMark)
	return nil
}

// DoctorCommand is the doctor command.
var DoctorCommand = &cobra.Command{
	Use:   "doctor [<server>]",
	Short: "Check that a server is ready to run projects",
	Long: `Check that a server is ready to run projects: SSH login works without
prompts, Docker and Docker Compose work without sudo, image pulls won't fail,
and there's enough disk space. Inside a project folder, it also checks that the
project's ports are free and defaults to the project's server.`,
	Args:         cobra.MaximumNArgs(1),
	RunE:         doctorMain,
	SilenceUsage: true,
}

// doctorConfiguration stores configuration for the doctor command.
var doctorConfiguration struct {
	// help indicates whether or not to show help information and exit.
	help bool
	// json indicates whether or not to print machine-readable output.
	json bool
	// hostOnly indicates whether or not to ignore any project in the working
	// directory and check only the server.
	hostOnly bool
}

func init() {
	flags := DoctorCommand.Flags()
	flags.SortFlags = false
	flags.BoolVarP(&doctorConfiguration.help, "help", "h", false, "Show help information")
	flags.BoolVar(&doctorConfiguration.json, "json", false, "Print results as JSON")
	flags.BoolVar(&doctorConfiguration.hostOnly, "host-only", false, "Check only the server, not a project in this folder")
}
