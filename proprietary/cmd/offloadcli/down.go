// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	projectcmd "github.com/rocketbyte/offload-runtime/cmd/offload/project"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

// downMain is the entry point for the down command.
func downMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	folder, err := openWorkingProject()
	if err != nil {
		return err
	}
	if exists, _ := fileExists(folder.sessionFile()); !exists {
		if folder.kind == fileMissing {
			return errors.New("no " + manifest.DisplayName + " in this folder; run \"eh up <server>\" first")
		}
		fmt.Fprintln(out, "This project isn't running.")
		return nil
	}
	if !folder.running() {
		fmt.Fprintln(out, "This project isn't running.")
		return nil
	}
	if err := projectcmd.Terminate(folder.sessionFile()); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s Stopped. The project's files stay on the server for a fast next start.\n", okMark)
	return nil
}

// DownCommand is the down command.
var DownCommand = &cobra.Command{
	Use:          "down",
	Short:        "Stop the project in this folder",
	Long:         "Run the project's before_stop hooks, stop its containers on the server, close its sync and port forwards, and run its after_stop hooks.",
	Args:         cobra.NoArgs,
	RunE:         recorded(downMain, always),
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
