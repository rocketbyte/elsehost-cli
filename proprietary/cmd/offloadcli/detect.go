// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/stack"
)

// ---------------------------------------------------------------------------
// offload detect
// ---------------------------------------------------------------------------

// jsonDetect is the JSON output of the detect command.
type jsonDetect struct {
	Directory string `json:"directory"`
	// ManifestExists indicates that offload.yml already exists, so the
	// draft is only for comparison.
	ManifestExists bool          `json:"manifestExists"`
	Draft          *jsonDraft    `json:"draft"`
	Manifest       *jsonManifest `json:"manifest"`
}

// detectMain is the entry point for the detect command.
func detectMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	if detectConfiguration.json {
		command.SilenceErrors = true
	}
	folder, err := openWorkingProject()
	if err != nil {
		if detectConfiguration.json {
			return jsonFailure(out, err)
		}
		return err
	}
	report, draft, content, err := scaffold(folder.directory, nil, detectConfiguration.separate)
	if err != nil {
		if detectConfiguration.json {
			return jsonFailure(out, err)
		}
		return err
	}
	exists := folder.kind == fileManifest

	if detectConfiguration.json {
		return writeJSON(out, &jsonDetect{
			Directory:      folder.directory,
			ManifestExists: exists,
			Draft:          toJSONDraft(report, draft, content),
			Manifest:       toJSONManifest(folder.file, false, draft.Manifest, nil, nil),
		})
	}

	printScaffold(out, report, draft)
	fmt.Fprintf(out, "\n--- %s (not written) ---\n%s---\n", manifest.FileName, content)
	switch folder.kind {
	case fileManifest:
		fmt.Fprintf(out, "\n%s already exists, and it's what runs. Compare it with the draft above.\n", manifest.FileName)
	case fileSession:
		fmt.Fprintf(out, "\n%s is a session-format project file, and it's what runs. To switch to a manifest, run \"offload init --force\".\n", manifest.FileName)
	default:
		fmt.Fprintf(out, "\nRun \"offload init\" to create %s from this draft.\n", manifest.FileName)
	}
	return nil
}

// DetectCommand is the detect command.
var DetectCommand = &cobra.Command{
	Use:   "detect",
	Short: "Show the offload.yml that Offload would create for this folder",
	Long: `Detect how to run the project in the current folder and print the offload.yml
that "offload init" would create, without writing anything.

Offload recognizes Compose files, monorepos (Nx, Turborepo, and npm, pnpm, or
Yarn workspaces), Node.js, Python, Go, Ruby, and Rust apps, apps with their
own Dockerfile, and the databases they use. Every decision is listed, and
guesses are marked.`,
	Args:         cobra.NoArgs,
	RunE:         detectMain,
	SilenceUsage: true,
}

// detectConfiguration stores configuration for the detect command.
var detectConfiguration struct {
	help     bool
	json     bool
	separate bool
}

// ---------------------------------------------------------------------------
// offload init
// ---------------------------------------------------------------------------

// initMain is the entry point for the init command.
func initMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	folder, err := openWorkingProject()
	if err != nil {
		return err
	}
	switch folder.kind {
	case fileManifest, fileSession:
		if !initConfiguration.force {
			return fmt.Errorf("%s already exists; compare it with \"offload detect\", or replace it with \"offload init --force\"", manifest.FileName)
		}
	}
	if folder.running() {
		return errors.New("stop the project first (\"offload down\")")
	}

	// The server isn't known yet, so only ports taken on this computer are
	// avoided; "offload up" also checks the server's.
	inUse := func(port int) bool { return port > 0 && port <= 65535 && localPortInUse(uint16(port)) }
	report, draft, content, err := scaffold(folder.directory, inUse, initConfiguration.separate)
	if err != nil {
		return err
	}
	printScaffold(out, report, draft)
	fmt.Fprintln(out)
	if err := writeManifest(out, folder, content); err != nil {
		return err
	}
	if draft.Empty {
		fmt.Fprintf(out, "Created %s with an example to fill in: Offload couldn't detect how to run this project.\n", manifest.FileName)
		return nil
	}
	fmt.Fprintf(out, "%s Created %s. It's yours: check it, edit it, and commit it. Then run \"offload up <server>\".\n",
		okMark, manifest.FileName)
	return nil
}

// InitCommand is the init command.
var InitCommand = &cobra.Command{
	Use:   "init",
	Short: "Create offload.yml from what Offload detects",
	Long: `Create offload.yml, the project manifest, from what Offload detects in the
current folder. The manifest describes how the project runs: its services and
lifecycle hooks. Guesses are marked TODO(offload) for you to check.

After that, the file is yours: Offload never changes it. "offload up" creates
it too when it's missing.`,
	Args:         cobra.NoArgs,
	RunE:         initMain,
	SilenceUsage: true,
}

// initConfiguration stores configuration for the init command.
var initConfiguration struct {
	help     bool
	force    bool
	separate bool
}

// ---------------------------------------------------------------------------
// offload eject
// ---------------------------------------------------------------------------

// ejectMain is the entry point for the eject command.
func ejectMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	folder, err := openWorkingProject()
	if err != nil {
		return err
	}
	if folder.kind != fileManifest {
		return fmt.Errorf("there's no manifest to eject; create one with \"offload init\"")
	}
	m, err := manifest.Parse(folder.content)
	if err != nil {
		return err
	}
	if m.Compose != "" {
		return fmt.Errorf("this project already runs its own Compose file (%s)", m.Compose)
	}
	if folder.running() {
		return errors.New("stop the project first (\"offload down\")")
	}

	files, err := stack.Build(m, stack.Options{ProjectName: folder.projectName(m), Eject: true})
	if err != nil {
		return err
	}
	targets := map[string][]byte{stack.EjectedComposeFile: files.Compose}
	if files.Entrypoint != nil {
		targets[stack.EjectedEntrypoint] = files.Entrypoint
	}
	if !ejectConfiguration.force {
		for target := range targets {
			if exists, _ := fileExists(folder.path(target)); exists {
				return fmt.Errorf("%s already exists; move it, or replace it with \"offload eject --force\"", target)
			}
		}
	}
	updated, err := manifest.UseCompose(folder.content, stack.EjectedComposeFile)
	if err != nil {
		return err
	}

	for _, target := range sortedKeys(targets) {
		mode := os.FileMode(0o644)
		if target == stack.EjectedEntrypoint {
			mode = 0o755
		}
		if err := os.MkdirAll(filepath.Dir(folder.path(target)), 0o755); err != nil {
			return fmt.Errorf("unable to create %s: %w", filepath.Dir(target), err)
		}
		if err := writeFileAtomic(folder.path(target), targets[target], mode); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s Wrote %s.\n", okMark, target)
	}
	if err := writeFileAtomic(folder.file, updated, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s %s now runs %s; its hooks and sync settings are unchanged.\n", okMark, manifest.FileName, stack.EjectedComposeFile)
	fmt.Fprintln(out, "The Compose file is yours to edit. Run it with \"offload up\".")
	return nil
}

// EjectCommand is the eject command.
var EjectCommand = &cobra.Command{
	Use:   "eject",
	Short: "Turn offload.yml's services into a Compose file you maintain",
	Long: `Write offload.yml's services as compose.yaml (and the script wrapper as
` + stack.EjectedEntrypoint + `), and point offload.yml at it. Hooks and sync
settings stay in offload.yml. Use this when you'd rather maintain a Compose
file directly.`,
	Args:         cobra.NoArgs,
	RunE:         ejectMain,
	SilenceUsage: true,
}

// ejectConfiguration stores configuration for the eject command.
var ejectConfiguration struct {
	help  bool
	force bool
}

func init() {
	flags := DetectCommand.Flags()
	flags.SortFlags = false
	flags.BoolVarP(&detectConfiguration.help, "help", "h", false, "Show help information")
	flags.BoolVar(&detectConfiguration.json, "json", false, "Print machine-readable output")
	flags.BoolVar(&detectConfiguration.separate, "separate-services", false, "Draft a service per app instead of a sandbox per toolchain")

	flags = InitCommand.Flags()
	flags.SortFlags = false
	flags.BoolVarP(&initConfiguration.help, "help", "h", false, "Show help information")
	flags.BoolVar(&initConfiguration.force, "force", false, "Replace an existing offload.yml (keeps a .bak copy)")
	flags.BoolVar(&initConfiguration.separate, "separate-services", false, "Draft a service per app instead of a sandbox per toolchain")

	flags = EjectCommand.Flags()
	flags.SortFlags = false
	flags.BoolVarP(&ejectConfiguration.help, "help", "h", false, "Show help information")
	flags.BoolVar(&ejectConfiguration.force, "force", false, "Replace existing files")
}
