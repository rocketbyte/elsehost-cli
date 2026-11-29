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

// upResult is what upRun determined before starting anything.
type upResult struct {
	// summary describes the project's server and forwards.
	summary *projectSummary
	// plan is the generated plan, or nil if an existing project file is used.
	plan *autoconfig.Plan
	// rendered is the generated project file content, or nil.
	rendered []byte
	// report is the result of the server checks, or nil if they were skipped.
	report *doctor.Report
	// running indicates that the project is already running.
	running bool
	// exists indicates that a project file already exists.
	exists bool
	// projectFile is the path to the project file.
	projectFile string
}

// upRun resolves the project (existing or generated) and runs the checks,
// writing human-readable progress to out. It doesn't write or start anything.
func upRun(out io.Writer, server string) (*upResult, error) {
	result := &upResult{}
	var err error
	if result.projectFile, err = projectFilePath(); err != nil {
		return nil, err
	}
	if result.exists, err = fileExists(result.projectFile); err != nil {
		return nil, fmt.Errorf("unable to check for project file: %w", err)
	}
	result.running = isRunning(result.projectFile)

	// A running project already holds its ports, so checking or starting it
	// again would only produce confusing errors. A dry run may still describe
	// it, which is how the desktop app shows running projects.
	if result.running && !upConfiguration.dryRun {
		return nil, errors.New("this project is already running (stop it with \"offload down\", or see it with \"offload project list\")")
	}

	// Use the existing project file unless asked to regenerate it. Otherwise,
	// generate one from the Compose file.
	if result.exists && !upConfiguration.regenerate {
		if result.summary, err = summarizeProjectFile(result.projectFile); err != nil {
			return nil, err
		}
		if server != "" && server != result.summary.server {
			return nil, fmt.Errorf("offload.yml runs this project on %q; edit it, or run \"offload up --regenerate %s\"",
				result.summary.server, server)
		}
		fmt.Fprintf(out, "Using offload.yml (server %q).\n", result.summary.server)
	} else {
		if server == "" {
			return nil, errors.New("specify the server to run on, for example: offload up homelab")
		}
		if result.plan, err = generatePlan(server); err != nil {
			return nil, err
		}
		plan := result.plan
		result.summary, result.rendered = summarizePlan(plan), plan.Render()
		fmt.Fprintf(out, "Generated a project file from %s for server %q:\n", plan.ComposeFile, server)
		fmt.Fprintf(out, "  sync . -> %s:%s (%d ignore patterns)\n", server, plan.RemoteDirectory, len(plan.Ignores))
		for _, forward := range plan.Forwards {
			fmt.Fprintf(out, "  forward localhost:%d -> %s port %d (service %q)\n",
				forward.LocalPort, server, forward.RemotePort, forward.Service)
		}
		printWarnings(out, plan.Warnings)
	}

	// Show what would be written for a dry run.
	if upConfiguration.dryRun && result.rendered != nil {
		fmt.Fprintf(out, "\n--- offload.yml (not written) ---\n%s---\n", result.rendered)
	}

	// Check the server and local ports. A running project holds its own
	// ports, so its port checks would only report false conflicts.
	if !upConfiguration.skipChecks && !result.running {
		fmt.Fprintf(out, "\nChecking %s...\n", result.summary.server)
		result.report = doctor.Run(context.Background(), doctor.Options{
			Server:      result.summary.server,
			LocalPorts:  result.summary.localPorts(),
			RemotePorts: result.summary.remotePorts(),
		})
		printReport(out, result.report)
	}
	return result, nil
}

// upMain is the entry point for the up command.
func upMain(command *cobra.Command, arguments []string) error {
	server := ""
	if len(arguments) == 1 {
		server = arguments[0]
	}

	// JSON output describes the plan, so it's only available for dry runs.
	if upConfiguration.json {
		command.SilenceErrors = true
		if !upConfiguration.dryRun {
			return jsonFailure(command.OutOrStdout(), errors.New("--json requires --dry-run"))
		}
		result, err := upRun(io.Discard, server)
		if err != nil {
			return jsonFailure(command.OutOrStdout(), err)
		}
		return writeJSON(command.OutOrStdout(), toJSONPlan(result))
	}

	out := command.OutOrStdout()
	result, err := upRun(out, server)
	if err != nil {
		return err
	}
	if result.report != nil && result.report.HasErrors() {
		return errors.New("fix the problems above, then run \"offload up\" again (or pass --skip-checks)")
	}
	if upConfiguration.dryRun {
		fmt.Fprintln(out, "\nDry run: nothing was written or started.")
		return nil
	}

	// Write the generated project file, keeping a backup of any file that
	// --regenerate replaces.
	if result.rendered != nil {
		if result.exists {
			if err := os.Rename(result.projectFile, result.projectFile+".bak"); err != nil {
				return fmt.Errorf("unable to back up existing project file: %w", err)
			}
			fmt.Fprintln(out, "\nSaved the previous project file as offload.yml.bak.")
		}
		if err := os.WriteFile(result.projectFile, result.rendered, 0644); err != nil {
			return fmt.Errorf("unable to write project file: %w", err)
		}
		fmt.Fprintln(out, "\nWrote offload.yml. Edit it any time; \"offload up\" will keep using it.")
		suggestGitignore(out, filepath.Dir(result.projectFile))
	}

	// Start the project.
	fmt.Fprintln(out, "\nStarting...")
	if err := projectcmd.Start(""); err != nil {
		return err
	}

	fmt.Fprintf(out, "\n%s Running on %s.\n", okMark, result.summary.server)
	for _, forward := range result.summary.forwards {
		if forward.localPort != 0 {
			fmt.Fprintf(out, "  http://localhost:%d  (%s)\n", forward.localPort, forward.name)
		}
	}
	fmt.Fprintln(out, "Stop it with: offload down")
	return nil
}

// toJSONPlan converts an up result into its JSON form.
func toJSONPlan(result *upResult) *jsonPlan {
	output := &jsonPlan{
		Server:      result.summary.server,
		Source:      "existing",
		Running:     result.running,
		ProjectFile: result.projectFile,
		Forwards:    []jsonForward{},
		Warnings:    []string{},
	}
	services := make(map[string]string)
	if plan := result.plan; plan != nil {
		output.Source = "generated"
		output.ComposeFile = plan.ComposeFile
		output.RemoteDirectory = plan.RemoteDirectory
		output.Ignores = plan.Ignores
		output.Warnings = append(output.Warnings, plan.Warnings...)
		for _, forward := range plan.Forwards {
			services[forward.Name] = forward.Service
		}
	}
	for _, forward := range result.summary.forwards {
		entry := jsonForward{
			Name:       forward.name,
			Service:    services[forward.name],
			LocalPort:  forward.localPort,
			RemotePort: forward.remotePort,
		}
		if forward.localPort != 0 {
			entry.URL = fmt.Sprintf("http://localhost:%d", forward.localPort)
		}
		output.Forwards = append(output.Forwards, entry)
	}
	if result.report != nil {
		output.Report = toJSONReport(result.summary.server, result.report)
	}
	return output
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
	// json indicates whether or not to print machine-readable output.
	json bool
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
	flags.BoolVar(&upConfiguration.json, "json", false, "With --dry-run, print the plan as JSON")
}
