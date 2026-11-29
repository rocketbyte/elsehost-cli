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
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/detect"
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
	// managed indicates that the existing project file is kept up to date
	// by "offload up", so it's replaced without a backup.
	managed bool
	// setup describes how the project runs, or nil for a hand-maintained
	// project file that doesn't use a generated Compose file.
	setup *setup
	// directory is the project directory.
	directory string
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
	result.directory = filepath.Dir(result.projectFile)
	if result.exists {
		if content, err := os.ReadFile(result.projectFile); err != nil {
			return nil, fmt.Errorf("unable to read project file: %w", err)
		} else {
			result.managed = autoconfig.IsManaged(content)
		}
	}

	// A running project already holds its ports, so checking or starting it
	// again would only produce confusing errors. A dry run may still describe
	// it, which is how the desktop app shows running projects.
	if result.running && !upConfiguration.dryRun {
		return nil, errors.New("this project is already running (stop it with \"offload down\", or see it with \"offload project list\")")
	}

	// Use the existing project file unless asked to regenerate it, or unless
	// it's managed by Offload. Otherwise, generate one from the Compose file
	// or from detection.
	if result.exists && result.managed && server == "" {
		summary, err := summarizeProjectFile(result.projectFile)
		if err != nil {
			return nil, err
		}
		server = summary.server
	}
	if result.exists && !upConfiguration.regenerate && !result.managed {
		if result.summary, err = summarizeProjectFile(result.projectFile); err != nil {
			return nil, err
		}
		if server != "" && server != result.summary.server {
			return nil, fmt.Errorf("offload.yml runs this project on %q; edit it, or run \"offload up --regenerate %s\"",
				result.summary.server, server)
		}
		fmt.Fprintf(out, "Using offload.yml (server %q).\n", result.summary.server)

		// A customized project file may still run the generated Compose
		// file, which is kept up to date with detection.
		if name := generatedProjectName(result.directory); name != "" {
			if result.setup, err = resolveSetup(result.directory, "", name, nil); err != nil {
				return nil, err
			}
			if result.setup.strategy != strategyDetect {
				result.setup = nil
			} else {
				printDetection(out, result.setup)
			}
		}
	} else {
		if server == "" {
			return nil, errors.New("specify the server to run on, for example: offload up homelab")
		}
		// Detected apps open at free ports. A running project holds its own
		// ports, so they aren't probed while describing it, and skipping the
		// checks skips contacting the server for its ports too.
		var portInUse func(int) bool
		if !result.running {
			portInUse = portProbe(server, upConfiguration.skipChecks)
		}
		if result.plan, result.setup, err = generatePlan(result.directory, server, portInUse); err != nil {
			if result.setup != nil {
				printDetection(out, result.setup)
			}
			return nil, err
		}
		plan := result.plan
		result.summary, result.rendered = summarizePlan(plan), plan.Render()
		if result.setup.strategy == strategyDetect {
			printDetection(out, result.setup)
			fmt.Fprintf(out, "Running %s in containers on %q:\n", describeApps(result.setup.report), server)
		} else {
			fmt.Fprintf(out, "Generated a project file from %s for server %q:\n", plan.ComposeFile, server)
		}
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
	if upConfiguration.dryRun && result.setup != nil && result.setup.generated != nil {
		fmt.Fprintf(out, "\n--- %s (not written) ---\n%s---\n", detect.GeneratedComposeFile, result.setup.generated.Compose)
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

	// Write the generated Compose file for detected projects.
	if result.setup != nil && result.setup.generated != nil {
		warning, err := writeGenerated(result.directory, result.setup.generated)
		if err != nil {
			return err
		}
		if warning != "" {
			printWarnings(out, []string{warning})
		}
	}

	// Write the generated project file, keeping a backup of any file that
	// --regenerate replaces (unless Offload manages it).
	if result.rendered != nil {
		if result.exists && !result.managed {
			if err := os.Rename(result.projectFile, result.projectFile+".bak"); err != nil {
				return fmt.Errorf("unable to back up existing project file: %w", err)
			}
			fmt.Fprintln(out, "\nSaved the previous project file as offload.yml.bak.")
		}
		if err := os.WriteFile(result.projectFile, result.rendered, 0644); err != nil {
			return fmt.Errorf("unable to write project file: %w", err)
		}
		if result.plan.Managed {
			fmt.Fprintf(out, "\nWrote offload.yml and %s. Customize them with %s (\"offload init\").\n",
				detect.GeneratedComposeFile, detect.ConfigFileName)
		} else {
			fmt.Fprintln(out, "\nWrote offload.yml. Edit it any time; \"offload up\" will keep using it.")
		}
		suggestGitignore(out, filepath.Dir(result.projectFile))
	}

	// Start the project.
	fmt.Fprintln(out, "\nStarting...")
	if err := projectcmd.Start(""); err != nil {
		return err
	}

	fmt.Fprintf(out, "\n%s Running on %s.\n", okMark, result.summary.server)
	// Databases and caches aren't web pages, so they're shown as addresses.
	services := make(map[string]bool)
	if result.setup != nil && result.setup.report != nil {
		for _, service := range result.setup.report.Services {
			services[service.Name] = true
		}
	}
	for _, forward := range result.summary.forwards {
		if forward.localPort == 0 {
			continue
		}
		owner := forward.name
		if service := strings.TrimSuffix(owner, fmt.Sprintf("-%d", forward.localPort)); services[service] {
			fmt.Fprintf(out, "  localhost:%d  (%s)\n", forward.localPort, service)
		} else {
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
		Strategy:    strategyExisting,
		Running:     result.running,
		ProjectFile: result.projectFile,
		Forwards:    []jsonForward{},
		Warnings:    []string{},
	}
	services := make(map[string]string)
	if result.setup != nil {
		output.Detection = toJSONDetection(result.directory, result.setup)
		if result.plan != nil || result.setup.strategy == strategyDetect {
			output.Strategy = result.setup.strategy
		}
	}
	output.Managed = result.managed || result.plan != nil && result.plan.Managed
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

// generatePlan builds a plan from the project's Compose file, or from
// detection when there isn't one. The setup is returned even on error when
// detection ran, so that its steps can be shown.
func generatePlan(directory, server string, portInUse func(int) bool) (*autoconfig.Plan, *setup, error) {
	name := projectNameFor(directory, upConfiguration.name)
	s, err := resolveSetup(directory, upConfiguration.composeFile, name, portInUse)
	if err != nil {
		return nil, s, err
	}
	plan, err := autoconfig.NewPlan(s.project, autoconfig.Options{
		Server:           server,
		ProjectDirectory: directory,
		ComposeFile:      s.composeFile,
		ProjectName:      upConfiguration.name,
		ExtraIgnores:     s.ignores,
		Managed:          s.strategy == strategyDetect,
	})
	return plan, s, err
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
	Short: "Run the project in this folder on a server",
	Long: `Run the project in the current folder on a server.

The first time, pass the SSH host to run on (a host alias from ~/.ssh/config
or user@host). Offload uses compose.yaml or docker-compose.yml when there is
one. Otherwise, it detects the project (Nx, Turborepo, and npm, pnpm, or Yarn
workspaces; Node.js, Python, Go, Ruby, and Rust apps; and the databases they
use) and runs each app in its own container, as described in
.offload/compose.yaml. Customize detection with offload.config.yml ("offload
init" creates one).

Offload writes an offload.yml that syncs this folder to the server and
forwards every published port to localhost, checks the server, and starts the
project. After that, run "offload up" with no arguments.`,
	Example: `  offload up homelab        # first run: generate offload.yml and start
  offload up                # later runs: reuse offload.yml
  offload up --dry-run vps  # show what would happen without changing anything
  offload detect            # show what Offload detects in this folder`,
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
