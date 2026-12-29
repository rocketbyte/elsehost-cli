// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/autoconfig"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/manifest"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/remote"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/stack"
)

var removeConfiguration struct {
	yes    bool
	dryRun bool
	json   bool
}

// jsonRemoval is the output of "offload remove --json".
type jsonRemoval struct {
	Server string `json:"server"`
	// Items are what's deleted (or would be, with --dry-run), as
	// "<kind> <name>": container, volume, network, image, folder, logins.
	Items   []string `json:"items"`
	Removed bool     `json:"removed"`
}

// removeMain removes everything the project created on its server.
func removeMain(command *cobra.Command, arguments []string) error {
	out := command.OutOrStdout()
	fail := func(err error) error {
		if removeConfiguration.json {
			command.SilenceErrors = true
			return jsonFailure(out, err)
		}
		return err
	}
	folder, err := openWorkingProject()
	if err != nil {
		return fail(err)
	}
	if folder.kind != fileManifest {
		return fail(errors.New("this needs the project's " + manifest.DisplayName + ", which names what to remove"))
	}
	// The project's name decides what's removed, so the file must be read
	// as it is, not guessed.
	m, err := manifest.Parse(folder.content)
	if err != nil {
		return fail(fmt.Errorf("fix %s first, so that the right project is removed: %w", manifest.DisplayName, err))
	}
	server := folder.rememberedServer()
	if len(arguments) == 1 {
		server = arguments[0]
	}
	if server == "" {
		return fail(errors.New("specify the server to remove the project from, for example: eh remove devbox"))
	}
	name := folder.projectName(m)
	removal := stack.Removal{
		ProjectName: name,
		Directory:   autoconfig.DefaultRemoteRoot + "/" + name,
		ComposeFile: stack.ComposeFile,
	}
	if m.Compose != "" {
		removal.ComposeFile = manifest.ProjectPath(m.Compose)
	}
	list, err := removal.ListScript(autoconfig.DefaultRemoteRoot)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(command.Context(), 30*time.Minute)
	defer cancel()

	result, err := remote.Run(ctx, server, list)
	if err != nil {
		return fail(err)
	}
	report := &jsonRemoval{Server: server, Items: []string{}}
	for _, line := range strings.Split(strings.TrimSpace(result.Output), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			report.Items = append(report.Items, line)
		}
	}
	running := folder.running()
	if !removeConfiguration.json {
		if len(report.Items) == 0 && !running {
			fmt.Fprintf(out, "Nothing of %s is left on %s.\n", name, serverName(server))
		} else {
			fmt.Fprintf(out, "Removing %s deletes from %s:\n", name, serverName(server))
			for _, item := range report.Items {
				kind, what, _ := strings.Cut(item, " ")
				fmt.Fprintf(out, "  %-9s %s\n", kind, what)
			}
			fmt.Fprintln(out, "Volumes hold data (such as databases), which can't be recovered. This folder and "+manifest.DisplayName+" stay as they are.")
		}
	}
	if removeConfiguration.dryRun || (len(report.Items) == 0 && !running) {
		if removeConfiguration.json {
			return writeJSON(out, report)
		}
		return nil
	}
	if !removeConfiguration.yes {
		if removeConfiguration.json {
			return fail(errors.New("pass --yes to remove the project"))
		}
		fmt.Fprint(out, "\nRemove it? [y/N] ")
		answer, _ := bufio.NewReader(command.InOrStdin()).ReadString('\n')
		if answer = strings.TrimSpace(answer); !strings.EqualFold(answer, "y") && !strings.EqualFold(answer, "yes") {
			return errors.New("canceled")
		}
	}

	// A running project stops first, with its stop hooks.
	if running {
		terminate := func() error { return stopProject(ctx, folder, folder.server()) }
		if removeConfiguration.json {
			terminate = func() error {
				return withOutputOnStderr(func() error { return stopProject(ctx, folder, folder.server()) })
			}
		}
		if err := terminate(); err != nil {
			return fail(fmt.Errorf("unable to stop the project: %w", err))
		}
	}
	if !running {
		// An earlier run whose state was deleted would sync the folder again.
		if err := withOutputOnStderr(func() error {
			_, err := stopLostIn(ctx, folder.directory)
			return err
		}); err != nil {
			return fail(err)
		}
	}
	script, err := removal.RemoveScript(autoconfig.DefaultRemoteRoot)
	if err != nil {
		return fail(err)
	}
	if _, err := remote.Run(ctx, server, script); err != nil {
		return fail(fmt.Errorf("some of the project couldn't be removed from %s (run \"eh remove\" again to retry): %w", serverName(server), err))
	}
	// This computer's files for running it there: the generated files and
	// the remembered server. The developer's choice of what runs stays.
	for _, path := range append([]string{stack.SessionFile, stack.SessionFile + ".lock", stack.DiscoveredPortsFile}, stack.GeneratedPaths...) {
		if err := os.RemoveAll(folder.path(path)); err != nil {
			return fail(fmt.Errorf("unable to remove %s: %w", path, err))
		}
	}
	report.Removed = true
	if removeConfiguration.json {
		sleepServer(ctx, io.Discard, server)
		return writeJSON(out, report)
	}
	fmt.Fprintf(out, "%s Removed %s from %s.\n", okMark, name, serverName(server))
	sleepServer(ctx, out, server)
	return nil
}

// withOutputOnStderr runs work that prints progress (such as stopping a
// project, with its hooks) to standard output, sending that output to
// standard error instead, so that --json output stays a single document.
func withOutputOnStderr(work func() error) error {
	// Status lines print to color's own copy of standard output.
	stdout, colorOutput := os.Stdout, color.Output
	os.Stdout, color.Output = os.Stderr, color.Error
	defer func() { os.Stdout, color.Output = stdout, colorOutput }()
	return work()
}

// RemoveCommand removes a project from its server.
var RemoveCommand = &cobra.Command{
	Use:   "remove [<server>]",
	Short: "Delete everything the project created on its server",
	Long: `Stop the project in this folder if it runs, and delete everything it created
on its server: its containers, networks, and volumes (with their data), the
images built for it, its folder (synced files, dependencies, and caches), and
its registry logins. Images that were pulled, such as databases, are shared
and stay. This folder and elsehost.yaml aren't touched, so "eh up" can
run the project again from scratch.

It lists what it deletes and asks first; --dry-run only lists it.`,
	Example: `  eh remove --dry-run   # list what would be deleted
  eh remove             # from the server it last ran on
  eh remove devbox --yes`,
	Args:         cobra.MaximumNArgs(1),
	RunE:         recorded(removeMain, func() bool { return !removeConfiguration.dryRun && !removeConfiguration.json }),
	SilenceUsage: true,
}

func init() {
	flags := RemoveCommand.Flags()
	flags.BoolVarP(&removeConfiguration.yes, "yes", "y", false, "Remove without asking")
	flags.BoolVar(&removeConfiguration.dryRun, "dry-run", false, "Only list what would be deleted")
	flags.BoolVar(&removeConfiguration.json, "json", false, "Print machine-readable output")
}
