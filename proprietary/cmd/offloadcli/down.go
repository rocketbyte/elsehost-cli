// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	projectcmd "github.com/rocketbyte/offload-runtime/cmd/offload/project"
)

// downMain is the entry point for the down command.
func downMain(command *cobra.Command, _ []string) error {
	projectFile, err := projectFilePath()
	if err != nil {
		return err
	}
	if exists, err := fileExists(projectFile); err != nil {
		return fmt.Errorf("unable to check for project file: %w", err)
	} else if !exists {
		return errors.New("no offload.yml in this folder; run \"offload up <server>\" first")
	}
	if !isRunning(projectFile) {
		fmt.Fprintln(command.OutOrStdout(), "This project isn't running.")
		return nil
	}
	if err := projectcmd.Terminate(""); err != nil {
		return err
	}
	fmt.Fprintf(command.OutOrStdout(), "%s Stopped. The project's files stay on the server for a fast next start.\n", okMark)
	return nil
}

// DownCommand is the down command.
var DownCommand = &cobra.Command{
	Use:          "down",
	Short:        "Stop the project in this folder",
	Long:         "Stop the project's containers on the server and close its sync and port forwards.",
	Args:         cobra.NoArgs,
	RunE:         downMain,
	SilenceUsage: true,
}

// downConfiguration stores configuration for the down command.
var downConfiguration struct {
	// help indicates whether or not to show help information and exit.
	help bool
}

func init() {
	flags := DownCommand.Flags()
	flags.SortFlags = false
	flags.BoolVarP(&downConfiguration.help, "help", "h", false, "Show help information")
}
