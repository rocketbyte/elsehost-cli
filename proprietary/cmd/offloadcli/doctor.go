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
	options := doctor.Options{}
	if len(arguments) == 1 {
		options.Server = arguments[0]
	}

	// If there's a project here, check its ports too, and default to its
	// server. A running project holds its own ports, so skip them then.
	projectFile, err := projectFilePath()
	if err != nil {
		return err
	}
	if exists, err := fileExists(projectFile); err != nil {
		return fmt.Errorf("unable to check for project file: %w", err)
	} else if exists {
		summary, err := summarizeProjectFile(projectFile)
		if err != nil {
			return err
		}
		if options.Server == "" {
			options.Server = summary.server
		}
		if options.Server == summary.server && !isRunning(projectFile) {
			options.LocalPorts, options.RemotePorts = summary.localPorts(), summary.remotePorts()
		}
	}
	if options.Server == "" {
		return errors.New("specify the server to check, for example: offload doctor homelab")
	}

	fmt.Fprintf(out, "Checking %s...\n", options.Server)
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
}

func init() {
	flags := DoctorCommand.Flags()
	flags.SortFlags = false
	flags.BoolVarP(&doctorConfiguration.help, "help", "h", false, "Show help information")
}
