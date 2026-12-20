package daemon

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/rocketbyte/offload-runtime/cmd"
	"github.com/rocketbyte/offload-runtime/cmd/external"

	"github.com/rocketbyte/offload-runtime/pkg/daemon"
	"github.com/rocketbyte/offload-runtime/pkg/naming"
	"github.com/rocketbyte/offload-runtime/pkg/platform"
)

// startMain is the entry point for the start command.
func startMain(_ *cobra.Command, _ []string) error {
	// If the daemon is registered with the system, it may have a different
	// start mechanism, so see if the system should handle it.
	if handled, err := daemon.RegisteredStart(); err != nil {
		return fmt.Errorf("unable to start daemon using system mechanism: %w", err)
	} else if handled {
		return nil
	}

	// Compute the path to the Mutagen CLI executable.
	var executablePath string
	var err error
	if !external.UsePathBasedLookupForDaemonStart {
		executablePath, err = os.Executable()
	} else {
		for _, name := range naming.Commands {
			if executablePath, err = exec.LookPath(platform.ExecutableName(name, runtime.GOOS)); err == nil {
				break
			}
		}
	}
	if err != nil {
		return fmt.Errorf("unable to determine executable path: %w", err)
	}

	// Restart in the background.
	daemonProcess := &exec.Cmd{
		Path:        executablePath,
		Args:        []string{naming.Command, "daemon", "run"},
		SysProcAttr: daemonProcessAttributes,
	}
	if err := daemonProcess.Start(); err != nil {
		return fmt.Errorf("unable to fork daemon: %w", err)
	}

	// Success.
	return nil
}

// startCommand is the start command.
var startCommand = &cobra.Command{
	Use:          "start",
	Short:        "Start the Elsehost daemon if it's not already running",
	Args:         cmd.DisallowArguments,
	RunE:         startMain,
	SilenceUsage: true,
}

// startConfiguration stores configuration for the start command.
var startConfiguration struct {
	// help indicates whether or not to show help information and exit.
	help bool
}

func init() {
	// Grab a handle for the command line flags.
	flags := startCommand.Flags()

	// Disable alphabetical sorting of flags in help output.
	flags.SortFlags = false

	// Manually add a help flag to override the default message. Cobra will
	// still implement its logic automatically.
	flags.BoolVarP(&startConfiguration.help, "help", "h", false, "Show help information")
}
