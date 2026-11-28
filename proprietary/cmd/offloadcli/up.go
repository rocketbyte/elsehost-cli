// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	projectcmd "github.com/rocketbyte/offload-runtime/cmd/offload/project"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/autoconfig"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/compose"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/doctor"
)

// upMain is the entry point for the up command.
func upMain(command *cobra.Command, arguments []string) error {
	out := command.OutOrStdout()
	server := ""
	if len(arguments) == 1 {
		server = arguments[0]
	}

	projectFile, err := projectFilePath()
	if err != nil {
		return err
	}
	exists, err := fileExists(projectFile)
	if err != nil {
		return fmt.Errorf("unable to check for project file: %w", err)
	}

	// A running project already holds its ports, so checking or starting it
	// again would only produce confusing errors.
	if isRunning(projectFile) {
		return errors.New("this project is already running (stop it with \"offload down\", or see it with \"offload project list\")")
	}

	// Use the existing project file unless asked to regenerate it. Otherwise,
	// generate one from the Compose file.
	var summary *projectSummary
	var rendered []byte
	if exists && !upConfiguration.regenerate {
		if summary, err = summarizeProjectFile(projectFile); err != nil {
			return err
		}
		if server != "" && server != summary.server {
			return fmt.Errorf("offload.yml runs this project on %q; edit it, or run \"offload up --regenerate %s\"",
				summary.server, server)
		}
		fmt.Fprintf(out, "Using offload.yml (server %q).\n", summary.server)
	} else {
		if server == "" {
			return errors.New("specify the server to run on, for example: offload up homelab")
		}
		plan, err := generatePlan(server)
		if err != nil {
			return err
		}
		summary, rendered = summarizePlan(plan), plan.Render()
		fmt.Fprintf(out, "Generated a project file from %s for server %q:\n", plan.ComposeFile, server)
		fmt.Fprintf(out, "  sync . -> %s:%s (%d ignore patterns)\n", server, plan.RemoteDirectory, len(plan.Ignores))
		for _, forward := range plan.Forwards {
			fmt.Fprintf(out, "  forward localhost:%d -> %s port %d (service %q)\n",
				forward.LocalPort, server, forward.RemotePort, forward.Service)
		}
		printWarnings(out, plan.Warnings)
	}

	// Show what would be written for a dry run.
	if upConfiguration.dryRun && rendered != nil {
		fmt.Fprintf(out, "\n--- offload.yml (not written) ---\n%s---\n", rendered)
	}

	// Check the server and local ports.
	if !upConfiguration.skipChecks {
		fmt.Fprintf(out, "\nChecking %s...\n", summary.server)
		report := doctor.Run(context.Background(), doctor.Options{
			Server:      summary.server,
			LocalPorts:  summary.localPorts(),
			RemotePorts: summary.remotePorts(),
		})
		printReport(out, report)
		if report.HasErrors() {
			return errors.New("fix the problems above, then run \"offload up\" again (or pass --skip-checks)")
		}
	}

	if upConfiguration.dryRun {
		fmt.Fprintln(out, "\nDry run: nothing was written or started.")
		return nil
	}

	// Write the generated project file, keeping a backup of any file that
	// --regenerate replaces.
	if rendered != nil {
		if exists {
			if err := os.Rename(projectFile, projectFile+".bak"); err != nil {
				return fmt.Errorf("unable to back up existing project file: %w", err)
			}
			fmt.Fprintln(out, "\nSaved the previous project file as offload.yml.bak.")
		}
		if err := os.WriteFile(projectFile, rendered, 0644); err != nil {
			return fmt.Errorf("unable to write project file: %w", err)
		}
		fmt.Fprintln(out, "\nWrote offload.yml. Edit it any time; \"offload up\" will keep using it.")
		suggestGitignore(out, filepath.Dir(projectFile))
	}

	// Start the project.
	fmt.Fprintln(out, "\nStarting...")
	if err := projectcmd.Start(""); err != nil {
		return err
	}

	fmt.Fprintf(out, "\n%s Running on %s.\n", okMark, summary.server)
	for _, forward := range summary.forwards {
		if forward.localPort != 0 {
			fmt.Fprintf(out, "  http://localhost:%d  (%s)\n", forward.localPort, forward.name)
		}
	}
	fmt.Fprintln(out, "Stop it with: offload down")
	return nil
}

// generatePlan builds a plan from the Compose file in the working directory.
func generatePlan(server string) (*autoconfig.Plan, error) {
	directory, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("unable to determine working directory: %w", err)
	}
	composeFile := upConfiguration.composeFile
	if composeFile == "" {
		if composeFile, err = compose.Find(directory); errors.Is(err, compose.ErrNotFound) {
			return nil, errors.New("no compose.yaml or docker-compose.yml found in this folder")
		} else if err != nil {
			return nil, err
		}
	}
	composeProject, err := compose.Load(filepath.Join(directory, composeFile))
	if err != nil {
		return nil, err
	}
	return autoconfig.NewPlan(composeProject, autoconfig.Options{
		Server:           server,
		ProjectDirectory: directory,
		ComposeFile:      composeFile,
		ProjectName:      upConfiguration.name,
	})
}

// suggestGitignore suggests ignoring the project lock file if the project has
// a .gitignore that doesn't mention it. It never edits the file itself.
func suggestGitignore(out io.Writer, directory string) {
	file, err := os.Open(filepath.Join(directory, ".gitignore"))
	if err != nil {
		return
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), "offload.yml.lock") {
			return
		}
	}
	fmt.Fprintln(out, "Tip: add \"offload.yml.lock\" to .gitignore; it only exists while the project runs.")
}

// UpCommand is the up command.
var UpCommand = &cobra.Command{
	Use:   "up [<server>]",
	Short: "Run the Compose project in this folder on a server",
	Long: `Run the Docker Compose project in the current folder on a server.

The first time, pass the SSH host to run on (a host alias from ~/.ssh/config
or user@host). Offload reads compose.yaml or docker-compose.yml, writes an
offload.yml that syncs this folder to the server and forwards every published
port to localhost, checks the server, and starts the project. After that, run
"offload up" with no arguments to reuse offload.yml.`,
	Example: `  offload up homelab        # first run: generate offload.yml and start
  offload up                # later runs: reuse offload.yml
  offload up --dry-run vps  # show what would happen without changing anything`,
	Args:         cobra.MaximumNArgs(1),
	RunE:         upMain,
	SilenceUsage: true,
}

// upConfiguration stores configuration for the up command.
var upConfiguration struct {
	// help indicates whether or not to show help information and exit.
	help bool
	// composeFile is the Compose file to use instead of the default.
	composeFile string
	// name is the project name to use instead of the folder name.
	name string
	// regenerate indicates whether or not to replace an existing offload.yml.
	regenerate bool
	// skipChecks indicates whether or not to skip server checks.
	skipChecks bool
	// dryRun indicates whether or not to stop before writing or starting.
	dryRun bool
}

func init() {
	flags := UpCommand.Flags()
	flags.SortFlags = false
	flags.BoolVarP(&upConfiguration.help, "help", "h", false, "Show help information")
	flags.StringVarP(&upConfiguration.composeFile, "compose-file", "f", "", "Use this Compose file instead of the default")
	flags.StringVar(&upConfiguration.name, "name", "", "Project name on the server (default: folder name)")
	flags.BoolVar(&upConfiguration.regenerate, "regenerate", false, "Replace an existing offload.yml (keeps a .bak copy)")
	flags.BoolVar(&upConfiguration.skipChecks, "skip-checks", false, "Don't check the server before starting")
	flags.BoolVar(&upConfiguration.dryRun, "dry-run", false, "Show the plan and run checks, but don't write or start anything")
}
