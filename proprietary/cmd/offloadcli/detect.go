// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/compose"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/detect"
)

// workingDirectory returns the current directory.
func workingDirectory() (string, error) {
	directory, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("unable to determine working directory: %w", err)
	}
	return directory, nil
}

// ---------------------------------------------------------------------------
// offload detect
// ---------------------------------------------------------------------------

// jsonDetect is the JSON output of the detect command.
type jsonDetect struct {
	Directory string         `json:"directory"`
	Strategy  string         `json:"strategy"`
	Detection *jsonDetection `json:"detection"`
	Compose   string         `json:"compose,omitempty"`
	Error     string         `json:"error,omitempty"`
}

// detectMain is the entry point for the detect command.
func detectMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	directory, err := workingDirectory()
	if err != nil {
		return err
	}
	name := projectNameFor(directory, detectConfiguration.name)

	// Always run detection, even if the project has a Compose file, so that
	// it's possible to see what detection would do.
	s, err := resolveSetup(directory, "", name, nil)
	if s != nil && s.strategy == strategyCompose {
		report, detectErr := detect.Run(directory)
		if detectErr == nil {
			s.report = report
		}
	}

	if detectConfiguration.json {
		command.SilenceErrors = true
		output := &jsonDetect{Directory: directory, Detection: toJSONDetection(directory, s)}
		if s != nil {
			output.Strategy = s.strategy
			if s.generated != nil {
				output.Compose = string(s.generated.Compose)
			}
		}
		if err != nil {
			output.Error = err.Error()
		}
		if output.Detection == nil && err != nil {
			return jsonFailure(out, err)
		}
		return writeJSON(out, output)
	}

	if s != nil {
		printDetection(out, s)
	}
	if err != nil {
		return err
	}
	if s.strategy == strategyCompose {
		fmt.Fprintf(out, "%s \"offload up\" runs %s. Set source: detect in %s to use detection instead.\n",
			okMark, s.composeFile, detect.ConfigFileName)
		return nil
	}
	fmt.Fprintf(out, "%s \"offload up\" runs %s.\n", okMark, describeApps(s.report))
	if detectConfiguration.compose {
		fmt.Fprintf(out, "\n--- %s ---\n%s", detect.GeneratedComposeFile, s.generated.Compose)
	} else {
		fmt.Fprintln(out, "See the generated Compose file with: offload detect --compose")
	}
	return nil
}

// DetectCommand is the detect command.
var DetectCommand = &cobra.Command{
	Use:   "detect",
	Short: "Show how Offload would run the project in this folder",
	Long: `Show how Offload would run the project in the current folder, and why.

Offload looks for a Compose file, then for monorepos (Nx, Turborepo, and npm,
pnpm, or Yarn workspaces), then for apps in this folder or its subfolders
(Node.js, Python, Go, Ruby, Rust, or a Dockerfile), and for the databases they
use. Nothing is written or started.`,
	Args:         cobra.NoArgs,
	RunE:         detectMain,
	SilenceUsage: true,
}

// detectConfiguration stores configuration for the detect command.
var detectConfiguration struct {
	help    bool
	name    string
	compose bool
	json    bool
}

// ---------------------------------------------------------------------------
// offload init
// ---------------------------------------------------------------------------

// initMain is the entry point for the init command.
func initMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	directory, err := workingDirectory()
	if err != nil {
		return err
	}
	path := filepath.Join(directory, detect.ConfigFileName)

	var config *detect.Config
	if initConfiguration.stdin {
		// Read a configuration as JSON (as written by the desktop app),
		// rejecting unknown fields like the YAML reader does.
		data, err := io.ReadAll(io.LimitReader(command.InOrStdin(), 1<<20))
		if err != nil {
			return fmt.Errorf("unable to read configuration: %w", err)
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		config = &detect.Config{}
		if err := decoder.Decode(config); err != nil {
			return fmt.Errorf("invalid configuration: %w", err)
		}
		if config.Version == 0 {
			config.Version = detect.ConfigVersion
		}
		if err := config.Validate(); err != nil {
			return fmt.Errorf("invalid configuration: %w", err)
		}
	} else {
		if exists, err := fileExists(path); err != nil {
			return err
		} else if exists && !initConfiguration.force {
			return fmt.Errorf("%s already exists (pass --force to replace it)", detect.ConfigFileName)
		}
		report, err := detect.Run(directory)
		if err != nil {
			return err
		}
		printDetection(out, &setup{report: report, configFound: true})
		config = detect.ConfigFromReport(report)
		if report.ComposeFile != "" {
			config.Source = detect.SourceAuto
		}
	}

	data, err := config.Marshal()
	if err != nil {
		return err
	}
	// Check that what's written reads back the same way.
	if _, err := detect.ParseConfig(data); err != nil {
		return fmt.Errorf("unable to write a valid configuration: %w", err)
	}
	if err := writeFileAtomic(path, data, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s Wrote %s. Edit it, then run \"offload up\" (or \"offload detect\" to check it).\n",
		okMark, detect.ConfigFileName)
	return nil
}

// InitCommand is the init command.
var InitCommand = &cobra.Command{
	Use:   "init",
	Short: "Create offload.config.yml from what Offload detects",
	Long: `Create offload.config.yml in the current folder, spelling out the apps and
services that Offload detects, so that you can adjust them. Commit the file so
that everyone runs the project the same way.`,
	Args:         cobra.NoArgs,
	RunE:         initMain,
	SilenceUsage: true,
}

// initConfiguration stores configuration for the init command.
var initConfiguration struct {
	help  bool
	force bool
	stdin bool
}

// ---------------------------------------------------------------------------
// offload eject
// ---------------------------------------------------------------------------

// ejectMain is the entry point for the eject command.
func ejectMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	directory, err := workingDirectory()
	if err != nil {
		return err
	}
	if existing, err := compose.Find(directory); err == nil {
		return fmt.Errorf("this project already has %s", existing)
	} else if !errors.Is(err, compose.ErrNotFound) {
		return err
	}
	entrypoint := filepath.Join(directory, filepath.FromSlash(detect.EjectedEntrypoint))
	if exists, err := fileExists(entrypoint); err != nil {
		return err
	} else if exists && !ejectConfiguration.force {
		return fmt.Errorf("%s already exists (pass --force to replace it)", detect.EjectedEntrypoint)
	}

	config, _, err := detect.LoadConfig(directory)
	if err != nil {
		return err
	}
	report, err := detect.Run(directory)
	if err != nil {
		return err
	}
	if err := report.Apply(config); err != nil {
		return err
	}
	generated, err := detect.Generate(report, detect.GenerateOptions{
		ProjectName: projectNameFor(directory, ejectConfiguration.name),
		Eject:       true,
	})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(entrypoint), 0o755); err != nil {
		return fmt.Errorf("unable to create %s: %w", filepath.Dir(detect.EjectedEntrypoint), err)
	}
	if err := writeFileAtomic(entrypoint, generated.Entrypoint, 0o755); err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(directory, "compose.yaml"), generated.Compose, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s Wrote compose.yaml and %s. They're yours to edit and commit.\n", okMark, detect.EjectedEntrypoint)
	var extra []string
	for _, ignore := range generated.Ignores {
		if ignore != "/"+detect.GeneratedHome && !containsIgnore(config.Ignore, ignore) {
			extra = append(extra, ignore)
		}
	}
	if len(extra) > 0 {
		fmt.Fprintf(out, "%s Add these to ignore in %s so that build output stays on the server: %s\n",
			warningMark, detect.ConfigFileName, strings.Join(extra, ", "))
	}
	if config.Source == detect.SourceDetect {
		fmt.Fprintf(out, "%s %s says source: detect; change it to auto so that \"offload up\" uses compose.yaml.\n",
			warningMark, detect.ConfigFileName)
	}
	fmt.Fprintln(out, "\"offload up\" uses compose.yaml from now on. If the project is running, restart it: offload down && offload up")
	return nil
}

// EjectCommand is the eject command.
var EjectCommand = &cobra.Command{
	Use:   "eject",
	Short: "Turn the detected setup into a compose.yaml you own",
	Long: `Write the setup that Offload detected (and offload.config.yml customizes) as a
compose.yaml in the current folder, with its entrypoint script in
docker/dev-entrypoint.sh. From then on, "offload up" uses compose.yaml, and you
can change anything Docker Compose supports.`,
	Args:         cobra.NoArgs,
	RunE:         ejectMain,
	SilenceUsage: true,
}

// ejectConfiguration stores configuration for the eject command.
var ejectConfiguration struct {
	help  bool
	force bool
	name  string
}

func init() {
	flags := DetectCommand.Flags()
	flags.SortFlags = false
	flags.BoolVarP(&detectConfiguration.help, "help", "h", false, "Show help information")
	flags.StringVar(&detectConfiguration.name, "name", "", "Project name on the server (default: folder name)")
	flags.BoolVar(&detectConfiguration.compose, "compose", false, "Also print the generated Compose file")
	flags.BoolVar(&detectConfiguration.json, "json", false, "Print machine-readable output")

	flags = InitCommand.Flags()
	flags.SortFlags = false
	flags.BoolVarP(&initConfiguration.help, "help", "h", false, "Show help information")
	flags.BoolVar(&initConfiguration.force, "force", false, "Replace an existing offload.config.yml")
	flags.BoolVar(&initConfiguration.stdin, "stdin", false, "Read the configuration as JSON from standard input")

	flags = EjectCommand.Flags()
	flags.SortFlags = false
	flags.BoolVarP(&ejectConfiguration.help, "help", "h", false, "Show help information")
	flags.BoolVar(&ejectConfiguration.force, "force", false, "Replace an existing "+detect.EjectedEntrypoint)
	flags.StringVar(&ejectConfiguration.name, "name", "", "Compose project name (default: folder name)")
}

// containsIgnore indicates whether an ignore list contains a pattern.
func containsIgnore(ignores []string, pattern string) bool {
	for _, ignore := range ignores {
		if ignore == pattern {
			return true
		}
	}
	return false
}
