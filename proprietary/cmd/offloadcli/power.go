// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rocketbyte/elsehost-cli/cmd/offload/daemon"
	"github.com/rocketbyte/elsehost-cli/pkg/grpcutil"
	"github.com/rocketbyte/elsehost-cli/pkg/logging"
	"github.com/rocketbyte/elsehost-cli/pkg/selection"
	synchronizationsvc "github.com/rocketbyte/elsehost-cli/pkg/service/synchronization"
	"github.com/rocketbyte/elsehost-cli/pkg/url"

	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/power"
)

// jsonPower is a server's power settings, in the output of "eh power list",
// "status", and "set" with --json.
type jsonPower struct {
	Server   string         `json:"server"`
	Settings power.Settings `json:"settings"`
	// Last is what last happened with the settings.
	Last *power.Event `json:"last,omitempty"`
	// NextOn is when the schedule turns the server on next.
	NextOn *time.Time `json:"nextOn,omitempty"`
}

// jsonPowerStatus is the output of "eh power status --json".
type jsonPowerStatus struct {
	jsonPower
	State power.State `json:"state"`
	// Problem is why a server that's on can't be used.
	Problem string `json:"problem,omitempty"`
	// Projects are the projects that run there, from any computer.
	Projects []string `json:"projects"`
}

// jsonPowerResult is the output of "eh power on" and "eh power off" with
// --json.
type jsonPowerResult struct {
	Server string      `json:"server"`
	State  power.State `json:"state"`
	// Changed indicates whether the server was turned on or off now.
	Changed bool `json:"changed"`
	// InUse names what uses a server that was left on because of it.
	InUse []string `json:"inUse,omitempty"`
}

// powerController turns servers on and off, writing progress to out.
func powerController(out io.Writer) *power.Controller {
	return &power.Controller{
		Syncs:    syncedFolders,
		Progress: func(message string) { fmt.Fprintln(out, message) },
	}
}

// syncedFolders names the folders that this computer syncs with a server.
func syncedFolders(ctx context.Context, server string) ([]string, error) {
	connection, err := daemon.Connect(true, true)
	if err != nil {
		return nil, fmt.Errorf("unable to connect to the Elsehost daemon: %w", err)
	}
	defer connection.Close()
	response, err := synchronizationsvc.NewSynchronizationClient(connection).List(ctx,
		&synchronizationsvc.ListRequest{Selection: &selection.Selection{All: true}})
	if err != nil {
		return nil, grpcutil.PeelAwayRPCErrorLayer(err)
	}
	var folders []string
	for _, state := range response.SessionStates {
		session := state.GetSession()
		if session.GetPaused() || !(reaches(session.GetAlpha(), server) || reaches(session.GetBeta(), server)) {
			continue
		}
		folder := session.GetAlpha()
		if folder.GetProtocol() != url.Protocol_Local {
			folder = session.GetBeta()
		}
		folders = append(folders, "the sync of "+filepath.Base(folder.GetPath()))
	}
	return folders, nil
}

// wakeServer gets the server ready for a project that starts: it's turned on
// if it's set to, and isn't turned off until result.release is called. It
// does nothing for dry runs, and for servers without power settings.
func (result *upResult) wakeServer(ctx context.Context, out io.Writer) error {
	if upConfiguration.dryRun {
		return nil
	}
	servers, err := power.Load()
	if err != nil {
		return err
	}
	entry, ok := servers[result.server]
	if !ok {
		return nil
	}
	if result.release, err = power.Reserve(result.server); err != nil {
		return err
	}
	if entry.AutoOn {
		_, err = powerController(out).TurnOn(ctx, result.server, power.TriggerProject)
	}
	return err
}

// sleepServer turns off a server that a project stopped on, if it's set to
// turn off when nothing runs there. The project has stopped either way, so
// problems are only shown.
func sleepServer(ctx context.Context, out io.Writer, server string) {
	servers, err := power.Load()
	if err == nil {
		if !servers[server].AutoOff {
			return
		}
		_, err = powerController(out).TurnOff(ctx, server, power.TriggerProject, false)
	}
	var inUse *power.InUseError
	if errors.As(err, &inUse) {
		fmt.Fprintf(out, "%s stays on: it's in use by %s.\n", server, strings.Join(inUse.By, ", "))
	} else if err != nil {
		fmt.Fprintf(out, "  %s %v\n", warningMark, err)
	}
}

var powerConfiguration struct {
	json   bool
	force  bool
	ifIdle bool

	on, off, schedule string
	autoOn, autoOff   bool
	wait              time.Duration
	settingsStdin     bool
}

// powerServer returns the server a power command is about: its argument, or
// the server of the project in this folder.
func powerServer(arguments []string) (string, error) {
	if len(arguments) == 1 {
		return arguments[0], power.ValidateServer(arguments[0])
	}
	folder, err := openWorkingProject()
	if err != nil {
		return "", err
	}
	server := folder.server()
	if server == "" {
		return "", errors.New("specify the server, for example: eh power status devbox")
	}
	return server, power.ValidateServer(server)
}

// powerRun wraps a power command so that its errors are JSON with --json.
func powerRun(run func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(command *cobra.Command, arguments []string) error {
		err := run(command, arguments)
		if err != nil && powerConfiguration.json {
			command.SilenceErrors = true
			if !errors.Is(err, errSilent) {
				return jsonFailure(command.OutOrStdout(), err)
			}
		}
		return err
	}
}

func toJSONPower(server string, entry power.Server) jsonPower {
	output := jsonPower{Server: server, Settings: entry.Settings, Last: entry.Last}
	if entry.Schedule != nil {
		if next := entry.Schedule.Next(time.Now()); !next.IsZero() {
			output.NextOn = &next
		}
	}
	return output
}

// printPower describes a server's settings.
func printPower(out io.Writer, entry jsonPower) {
	settings := entry.Settings
	orNone := func(text string) string {
		if text == "" {
			return "not set"
		}
		return text
	}
	yesNo := map[bool]string{true: "yes", false: "no"}
	fmt.Fprintf(out, "  Turn on:   %s\n", orNone(settings.On))
	fmt.Fprintf(out, "  Turn off:  %s\n", orNone(settings.Off))
	fmt.Fprintf(out, "  On when a project starts:          %s\n", yesNo[settings.AutoOn])
	fmt.Fprintf(out, "  Off when the last project stops:   %s\n", yesNo[settings.AutoOff])
	schedule := "no"
	if settings.Schedule != nil {
		schedule = settings.Schedule.String()
		if entry.NextOn != nil {
			schedule += " (next: " + entry.NextOn.Format("Mon Jan 2, 15:04") + ")"
		}
	}
	fmt.Fprintf(out, "  On at a set time:                  %s\n", schedule)
	if last := entry.Last; last != nil {
		outcome := "turned " + last.Action
		if last.Error != "" {
			outcome = "failed to turn " + last.Action + ": " + last.Error
		}
		fmt.Fprintf(out, "  Last: %s, by a %s: %s\n", last.At.Local().Format("Mon Jan 2, 15:04"), last.Trigger, outcome)
	}
}

func powerListMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	servers, err := power.Load()
	if err != nil {
		return err
	}
	entries := []jsonPower{}
	for _, server := range sortedKeys(servers) {
		entries = append(entries, toJSONPower(server, servers[server]))
	}
	if powerConfiguration.json {
		return writeJSON(out, map[string]any{"servers": entries})
	}
	if len(entries) == 0 {
		fmt.Fprintln(out, "No server has power settings. See \"eh power set --help\".")
	}
	for _, entry := range entries {
		fmt.Fprintln(out, entry.Server)
		printPower(out, entry)
	}
	return nil
}

func powerStatusMain(command *cobra.Command, arguments []string) error {
	out := command.OutOrStdout()
	server, err := powerServer(arguments)
	if err != nil {
		return err
	}
	servers, err := power.Load()
	if err != nil {
		return err
	}
	status := jsonPowerStatus{jsonPower: toJSONPower(server, servers[server]), Projects: []string{}}
	state, problem := power.Probe(command.Context(), server)
	if state == "" {
		return problem
	}
	status.State = state
	if state == power.StateOn && problem == nil {
		var projects []string
		if projects, problem = power.Projects(command.Context(), server); problem == nil {
			status.Projects = append(status.Projects, projects...)
		}
	}
	if problem != nil {
		status.Problem = problem.Error()
	}
	if powerConfiguration.json {
		return writeJSON(out, status)
	}
	fmt.Fprintf(out, "%s is %s.\n", server, state)
	if status.Problem != "" {
		fmt.Fprintf(out, "  %s %s\n", warningMark, status.Problem)
	}
	if len(status.Projects) > 0 {
		fmt.Fprintf(out, "  Running:   %s\n", strings.Join(status.Projects, ", "))
	}
	printPower(out, status.jsonPower)
	return nil
}

func powerOnMain(command *cobra.Command, arguments []string) error {
	out := command.OutOrStdout()
	server, err := powerServer(arguments)
	if err != nil {
		return err
	}
	progress := out
	if powerConfiguration.json {
		progress = io.Discard
	}
	changed, err := powerController(progress).TurnOn(command.Context(), server, power.TriggerCommand)
	if err != nil {
		return err
	}
	if powerConfiguration.json {
		return writeJSON(out, jsonPowerResult{Server: server, State: power.StateOn, Changed: changed})
	}
	if !changed {
		fmt.Fprintf(out, "%s is already on.\n", server)
	}
	return nil
}

func powerOffMain(command *cobra.Command, arguments []string) error {
	out := command.OutOrStdout()
	server, err := powerServer(arguments)
	if err != nil {
		return err
	}
	progress := out
	if powerConfiguration.json {
		progress = io.Discard
	}
	changed, err := powerController(progress).TurnOff(command.Context(), server, power.TriggerCommand, powerConfiguration.force)
	var inUse *power.InUseError
	if errors.As(err, &inUse) {
		if powerConfiguration.json {
			if err := writeJSON(out, jsonPowerResult{Server: server, State: power.StateOn, InUse: inUse.By}); err != nil {
				return err
			}
		} else if powerConfiguration.ifIdle {
			fmt.Fprintf(out, "%s stays on: it's in use by %s.\n", server, strings.Join(inUse.By, ", "))
		}
		if powerConfiguration.ifIdle {
			return nil
		}
		if powerConfiguration.json {
			return errSilent
		}
		return fmt.Errorf("%w; stop it first, or pass --force to turn the server off anyway", err)
	}
	if err != nil {
		return err
	}
	if powerConfiguration.json {
		return writeJSON(out, jsonPowerResult{Server: server, State: power.StateOff, Changed: changed})
	}
	if !changed {
		fmt.Fprintf(out, "%s is already off.\n", server)
	}
	return nil
}

func powerSetMain(command *cobra.Command, arguments []string) error {
	out, flags := command.OutOrStdout(), command.Flags()
	server := arguments[0]
	var schedule *power.Schedule
	if powerConfiguration.schedule != "" && powerConfiguration.schedule != "off" {
		var err error
		if schedule, err = power.ParseSchedule(powerConfiguration.schedule); err != nil {
			return err
		}
	}
	settings, err := power.Set(server, func(settings *power.Settings) error {
		if powerConfiguration.settingsStdin {
			*settings = power.Settings{}
			decoder := json.NewDecoder(io.LimitReader(command.InOrStdin(), 64*1024))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(settings); err != nil {
				return fmt.Errorf("unable to read the settings: %w", err)
			}
			return nil
		}
		if flags.Changed("on") {
			settings.On = strings.TrimSpace(powerConfiguration.on)
		}
		if flags.Changed("off") {
			settings.Off = strings.TrimSpace(powerConfiguration.off)
		}
		if flags.Changed("auto-on") {
			settings.AutoOn = powerConfiguration.autoOn
		}
		if flags.Changed("auto-off") {
			settings.AutoOff = powerConfiguration.autoOff
		}
		if flags.Changed("wait") {
			settings.WaitSeconds = int(powerConfiguration.wait.Seconds())
		}
		if flags.Changed("schedule") {
			settings.Schedule = schedule
		}
		return nil
	})
	if err != nil {
		return err
	}
	// The daemon runs schedules, so it has to be running.
	if settings.Schedule != nil {
		connection, err := daemon.Connect(true, true)
		if err != nil {
			return fmt.Errorf("the settings are saved, but the Elsehost daemon, which runs the schedule, didn't start: %w", err)
		}
		connection.Close()
	}
	entry := toJSONPower(server, power.Server{Settings: settings})
	if powerConfiguration.json {
		return writeJSON(out, entry)
	}
	fmt.Fprintf(out, "%s Saved for %s, on this computer.\n", okMark, server)
	printPower(out, entry)
	return nil
}

func powerUnsetMain(command *cobra.Command, arguments []string) error {
	out, server := command.OutOrStdout(), arguments[0]
	had, err := power.Unset(server)
	if err != nil {
		return err
	}
	if powerConfiguration.json {
		return writeJSON(out, map[string]any{"server": server, "removed": had})
	}
	if had {
		fmt.Fprintf(out, "%s Forgot how to turn %s on and off.\n", okMark, server)
	} else {
		fmt.Fprintf(out, "%s has no power settings.\n", server)
	}
	return nil
}

// PowerCommand turns servers on and off.
var PowerCommand = &cobra.Command{
	Use:   "power",
	Short: "Turn a server on and off, by hand, with its projects, or at a set time",
	Long: `Turn a server on and off with two commands that you set once for it. Elsehost
runs the same two commands wherever it turns the server on or off: with
"eh power on" and "eh power off", when projects start and stop, at a set time,
and in the desktop app.`,
	Example: `  eh power set devbox --on "wakeonlan 00:11:22:33:44:55" \
      --off 'ssh "$ELSEHOST_SERVER" sudo systemctl suspend'
  eh power set devbox --auto-on --auto-off      # follow its projects
  eh power set devbox --schedule "mon-fri 08:00"
  eh power on devbox
  eh power off --if-idle    # this project's server, such as when an agent is done`,
	Args: cobra.NoArgs,
	RunE: func(command *cobra.Command, _ []string) error { return command.Help() },
}

func init() {
	list := &cobra.Command{
		Use: "list", Short: "List the servers with power settings",
		Args: cobra.NoArgs, RunE: powerRun(powerListMain), SilenceUsage: true,
	}
	status := &cobra.Command{
		Use: "status [<server>]", Short: "Show whether a server is on, what runs there, and its settings",
		Args: cobra.MaximumNArgs(1), RunE: powerRun(powerStatusMain), SilenceUsage: true,
	}
	on := &cobra.Command{
		Use: "on [<server>]", Short: "Turn a server on, and wait until it's ready",
		Long: `Turn a server on, unless it already is, and wait until projects can run on it.
Without a server, it's the one the project in this folder runs on.`,
		Args: cobra.MaximumNArgs(1), RunE: powerRun(powerOnMain), SilenceUsage: true,
	}
	off := &cobra.Command{
		Use: "off [<server>]", Short: "Turn a server off, if nothing runs there",
		Long: `Turn a server off, and wait until it stops answering. Without a server, it's
the one the project in this folder runs on.

It's refused while projects run there, from this computer or another, unless
you pass --force. An agent or script that finished its work can run it with
--if-idle, which leaves a server in use on without failing.`,
		Args: cobra.MaximumNArgs(1), RunE: powerRun(powerOffMain), SilenceUsage: true,
	}
	set := &cobra.Command{
		Use: "set <server>", Short: "Set how and when a server turns on and off",
		Long: `Set how and when a server turns on and off. Settings you don't pass stay as
they are. They're kept on this computer, for the server name you pass to
"eh up".

The commands run on this computer, in your system shell, with the server's
name in the ELSEHOST_SERVER environment variable. Don't write passwords or
tokens in them: put those in a script that only you can read, and run that.`,
		Example: `  eh power set devbox --on "wakeonlan 00:11:22:33:44:55"
  eh power set devbox --off 'ssh "$ELSEHOST_SERVER" sudo systemctl suspend'
  eh power set devbox --auto-on --auto-off
  eh power set devbox --auto-off=false          # keep it on
  eh power set devbox --schedule "mon-fri 08:00"
  eh power set devbox --schedule off`,
		Args: cobra.ExactArgs(1), RunE: powerRun(powerSetMain), SilenceUsage: true,
	}
	unset := &cobra.Command{
		Use: "unset <server>", Short: "Forget a server's power settings",
		Args: cobra.ExactArgs(1), RunE: powerRun(powerUnsetMain), SilenceUsage: true,
	}

	off.Flags().BoolVar(&powerConfiguration.ifIdle, "if-idle", false, "Leave a server in use on, without failing")
	off.Flags().BoolVar(&powerConfiguration.force, "force", false, "Turn it off even if projects run there")
	off.MarkFlagsMutuallyExclusive("if-idle", "force")

	flags := set.Flags()
	flags.SortFlags = false
	flags.StringVar(&powerConfiguration.on, "on", "", "Command that turns the server on (\"\" to clear)")
	flags.StringVar(&powerConfiguration.off, "off", "", "Command that turns the server off (\"\" to clear)")
	flags.BoolVar(&powerConfiguration.autoOn, "auto-on", false, "Turn it on when a project starts there")
	flags.BoolVar(&powerConfiguration.autoOff, "auto-off", false, "Turn it off when its last project stops")
	flags.StringVar(&powerConfiguration.schedule, "schedule", "", "Turn it on at a set time, such as \"mon-fri 08:00\" (\"off\" to clear)")
	flags.DurationVar(&powerConfiguration.wait, "wait", power.DefaultWait, "How long it may take to turn on")
	flags.BoolVar(&powerConfiguration.settingsStdin, "settings-stdin", false, "Read all settings from standard input, as the JSON that \"eh power list --json\" prints")
	for _, name := range []string{"on", "off", "auto-on", "auto-off", "schedule", "wait"} {
		set.MarkFlagsMutuallyExclusive("settings-stdin", name)
	}

	PowerCommand.AddCommand(list, status, on, off, set, unset)
	PowerCommand.PersistentFlags().BoolVar(&powerConfiguration.json, "json", false, "Print machine-readable output")

	daemon.Background = append(daemon.Background, func(ctx context.Context, logger *logging.Logger) {
		power.RunSchedules(ctx, func(server string, err error) {
			logger.Warn("Unable to turn on", server, "at its scheduled time:", err)
		})
	})
}
