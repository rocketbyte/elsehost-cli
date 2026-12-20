package main

import (
	isatty "github.com/mattn/go-isatty"
	"os"

	"github.com/spf13/cobra"

	"github.com/fatih/color"

	"github.com/rocketbyte/offload-runtime/cmd"
	"github.com/rocketbyte/offload-runtime/cmd/offload/daemon"
	"github.com/rocketbyte/offload-runtime/cmd/offload/forward"
	"github.com/rocketbyte/offload-runtime/cmd/offload/project"
	"github.com/rocketbyte/offload-runtime/cmd/offload/sync"

	"github.com/rocketbyte/offload-runtime/pkg/mutagen"
	"github.com/rocketbyte/offload-runtime/pkg/naming"
	"github.com/rocketbyte/offload-runtime/pkg/prompting"

	"github.com/rocketbyte/offload-runtime/proprietary/cmd/offloadcli"
)

// rootMain is the entry point for the root command.
func rootMain(command *cobra.Command, _ []string) error {
	// If no commands were given, then print help information and bail. We don't
	// have to worry about warning about arguments being present here (which
	// would be incorrect usage) because arguments can't even reach this point
	// (they will be mistaken for subcommands and a error will be displayed).
	command.Help()

	// Success.
	return nil
}

// rootCommand is the root command.
var rootCommand = &cobra.Command{
	Use:          naming.Command,
	Version:      mutagen.Version,
	Short:        "Run your projects on any machine and use them on localhost",
	RunE:         rootMain,
	SilenceUsage: true,
}

// rootConfiguration stores configuration for the root command.
var rootConfiguration struct {
	// help indicates whether or not to show help information and exit.
	help bool
}

func init() {
	// Disable alphabetical sorting of commands in help output. This is a global
	// setting that affects all Cobra command instances.
	cobra.EnableCommandSorting = false

	// Disable Cobra's use of mousetrap. This breaks daemon registration on
	// Windows because it tries to enforce that the CLI only be launched from
	// a console, which it's not when running automatically.
	cobra.MousetrapHelpText = ""

	// Set the template used by the version flag.
	rootCommand.SetVersionTemplate("Elsehost version {{ .Version }}\n")

	// Grab a handle for the command line flags.
	flags := rootCommand.Flags()

	// Disable alphabetical sorting of flags in help output.
	flags.SortFlags = false

	// Manually add a help flag to override the default message. Cobra will
	// still implement its logic automatically.
	flags.BoolVarP(&rootConfiguration.help, "help", "h", false, "Show help information")

	// Hide Cobra's completion command.
	rootCommand.CompletionOptions.HiddenDefaultCmd = true

	// Register commands.
	rootCommand.AddCommand(
		offloadcli.UpCommand,
		offloadcli.DownCommand,
		offloadcli.RemoveCommand,
		offloadcli.ReconnectCommand,
		offloadcli.DoctorCommand,
		offloadcli.InspectCommand,
		offloadcli.DetectCommand,
		offloadcli.InitCommand,
		offloadcli.EjectCommand,
		offloadcli.ConfigureCommand,
		offloadcli.MCPCommand,
		offloadcli.SelectCommand,
		offloadcli.StartCommand,
		offloadcli.StopCommand,
		offloadcli.StatusCommand,
		offloadcli.PortsCommand,
		offloadcli.ShareCommand,
		sync.SyncCommand,
		forward.ForwardCommand,
		project.ProjectCommand,
		daemon.DaemonCommand,
		versionCommand,
		legalCommand,
		generateCommand,
	)

	// Enable color output support for all commands in the hierarchy.
	rootCommand.SetOut(color.Output)
	rootCommand.SetErr(color.Error)
}

func main() {
	// Check if a prompting environment is set. If so, treat this as a prompt
	// request. Prompting is sort of a special pseudo-command that's indicated
	// by the presence of an environment variable, and hence it has to be
	// handled in a bit of a special manner.
	if _, ok := os.LookupEnv(prompting.PrompterEnvironmentVariable); ok {
		if err := promptMain(os.Args[1:]); err != nil {
			cmd.Fatal(err)
		}
		return
	}

	// Handle terminal compatibility issues. If this call returns, it means that
	// we should proceed normally.
	cmd.HandleTerminalCompatibility()

	// Someone running the CLI by its old name in a terminal learns its new one.
	naming.NoteLegacyName(naming.InvokedName(os.Args[0]),
		isatty.IsTerminal(os.Stderr.Fd()) || isatty.IsCygwinTerminal(os.Stderr.Fd()), os.Stderr)

	// Execute the root command.
	if err := rootCommand.Execute(); err != nil {
		os.Exit(1)
	}
}
