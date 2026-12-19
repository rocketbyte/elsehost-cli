// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/remote"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/stack"
)

// ---------------------------------------------------------------------------
// The developer's choice of what runs, kept per computer in
// .offload/selection.json.
// ---------------------------------------------------------------------------

// loadSelection reads this computer's selection; a missing file means
// everything, in the default environment.
func loadSelection(folder *projectFolder) (stack.Selection, error) {
	var selection stack.Selection
	data, err := os.ReadFile(folder.path(stack.SelectionFile))
	if errors.Is(err, os.ErrNotExist) {
		return selection, nil
	} else if err != nil {
		return selection, err
	}
	if err := json.Unmarshal(data, &selection); err != nil {
		return selection, fmt.Errorf("unable to read %s: %w", stack.SelectionFile, err)
	}
	return selection, nil
}

// saveSelection writes this computer's selection.
func saveSelection(folder *projectFolder, selection stack.Selection) error {
	if err := os.MkdirAll(folder.path(stack.Dir), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(folder.path(stack.Gitignore)); errors.Is(err, os.ErrNotExist) {
		if err := writeFileAtomic(folder.path(stack.Gitignore), []byte(stack.GitignoreContent), 0o644); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(selection, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(folder.path(stack.SelectionFile), append(data, '\n'), 0o644)
}

// leaves returns what can be chosen one by one: the processes of sandboxes
// and the other enabled services.
func leaves(m *manifest.Manifest) []string {
	var names []string
	for _, service := range m.Services.Enabled() {
		if len(service.Processes) == 0 {
			names = append(names, service.Name)
		}
		for _, process := range service.Processes {
			names = append(names, process.Name)
		}
	}
	return names
}

// expand turns a selection's names into leaves: a sandbox chosen by name
// stands for all of its processes, and nil for everything.
func expand(m *manifest.Manifest, only []string) []string {
	if only == nil {
		return leaves(m)
	}
	var names []string
	for _, name := range only {
		if service := m.Services.Get(name); service != nil && len(service.Processes) > 0 {
			for _, process := range service.Processes {
				names = appendUnique(names, process.Name)
			}
			continue
		}
		names = appendUnique(names, name)
	}
	return names
}

// withNames adds or removes names from a selection, keeping it minimal:
// choosing everything is stored as no names.
func withNames(m *manifest.Manifest, selection stack.Selection, names []string, add bool) stack.Selection {
	current := expand(m, selection.Only)
	for _, name := range expand(m, names) {
		if add {
			current = appendUnique(current, name)
		} else {
			current = slices.DeleteFunc(current, func(item string) bool { return item == name })
		}
	}
	all := leaves(m)
	selection.Only = nil
	if len(current) != len(all) {
		// In manifest order, for stable files and output.
		for _, name := range all {
			if slices.Contains(current, name) {
				selection.Only = append(selection.Only, name)
			}
		}
		if len(selection.Only) == 0 {
			selection.Only = []string{}
		}
	}
	return selection
}

// splitNames reads comma- or space-separated names.
func splitNames(values []string) []string {
	var names []string
	for _, value := range values {
		for _, name := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' }) {
			names = appendUnique(names, name)
		}
	}
	return names
}

// openManifest opens the project's offload.yml for commands that need one.
func openManifest() (*projectFolder, *manifest.Manifest, error) {
	folder, err := openWorkingProject()
	if err != nil {
		return nil, nil, err
	}
	if folder.kind != fileManifest {
		return nil, nil, errors.New("this needs an offload.yml with services; create one with \"offload init\"")
	}
	m, err := manifest.Parse(folder.content)
	if err != nil {
		return nil, nil, err
	}
	return folder, m, nil
}

// jsonSelection describes what runs on this computer.
type jsonSelection struct {
	// Only are the chosen services and processes; null means everything.
	Only []string `json:"only"`
	// Environment is the chosen environment, or the default.
	Environment string `json:"environment,omitempty"`
	// Environments are the ones to choose from, the default first.
	Environments []string `json:"environments"`
	// Names are what can be chosen: services, and the processes of
	// sandboxes.
	Names []string `json:"names"`
	// Starts are the services that start, with what they depend on.
	Starts []string `json:"starts"`
	// Chosen are the names that run: services, and processes of sandboxes
	// (a sandbox chosen by name stands for its processes).
	Chosen []string `json:"chosen"`
	// Supports are, for each name that lists environments, the ones it
	// supports; in others, it runs its own default. Names without
	// environments run the same in every environment.
	Supports map[string][]string `json:"supports"`
}

func describeSelection(m *manifest.Manifest, selection stack.Selection) (*jsonSelection, error) {
	result := &jsonSelection{
		Only:         selection.Only,
		Environments: m.Environments.Names(),
		Names:        leaves(m),
		Chosen:       expand(m, selection.Only),
		Starts:       []string{},
		Supports:     stack.Supports(m),
	}
	if selection.Only != nil && len(selection.Only) == 0 {
		// Nothing is chosen yet: valid to show, not to start.
		resolved, err := stack.Resolve(m, stack.Selection{Environment: selection.Environment})
		if err != nil {
			return nil, err
		}
		result.Environment = resolved.Environment
	} else {
		resolved, err := stack.Resolve(m, selection)
		if err != nil {
			return nil, err
		}
		result.Environment, result.Starts = resolved.Environment, resolved.Start
	}
	if result.Chosen == nil {
		result.Chosen = []string{}
	}
	if result.Environments == nil {
		result.Environments = []string{}
	}
	return result, nil
}

// ---------------------------------------------------------------------------
// offload select
// ---------------------------------------------------------------------------

var selectConfiguration struct {
	only        []string
	all, none   bool
	add, remove []string
	environment string
	json        bool
}

func selectMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	options := &selectConfiguration
	fail := func(err error) error {
		if options.json {
			command.SilenceErrors = true
			return jsonFailure(out, err)
		}
		return err
	}
	folder, m, err := openManifest()
	if err != nil {
		return fail(err)
	}
	selection, err := loadSelection(folder)
	if err != nil {
		return fail(err)
	}
	changed := false
	switch {
	case options.all:
		selection.Only, changed = nil, true
	case options.none:
		selection.Only, changed = []string{}, true
	case len(options.only) > 0:
		selection = withNames(m, stack.Selection{Only: []string{}, Environment: selection.Environment}, splitNames(options.only), true)
		changed = true
	}
	if len(options.add) > 0 {
		selection, changed = withNames(m, selection, splitNames(options.add), true), true
	}
	if len(options.remove) > 0 {
		selection, changed = withNames(m, selection, splitNames(options.remove), false), true
	}
	if command.Flags().Changed("env") {
		selection.Environment, changed = options.environment, true
	}
	described, err := describeSelection(m, selection)
	if err != nil {
		return fail(err)
	}
	if changed {
		if err := saveSelection(folder, selection); err != nil {
			return fail(err)
		}
	}
	if options.json {
		return writeJSON(out, described)
	}
	printSelection(out, m, described)
	if changed && folder.running() {
		fmt.Fprintln(out, "\nThe project is running: start or stop apps now with \"offload start\" and \"offload stop\", or restart it.")
	}
	return nil
}

func printSelection(out interface{ Write([]byte) (int, error) }, m *manifest.Manifest, selection *jsonSelection) {
	if selection.Environment != "" {
		fmt.Fprintf(out, "Environment: %s (of %s)\n", selection.Environment, strings.Join(selection.Environments, ", "))
	}
	chosen := expand(m, selection.Only)
	fmt.Fprintln(out, "Runs:")
	for _, name := range selection.Names {
		mark := " "
		if slices.Contains(chosen, name) {
			mark = okMark
		}
		note := ""
		if supports, ok := selection.Supports[name]; ok && selection.Environment != "" && !slices.Contains(supports, selection.Environment) {
			note = fmt.Sprintf("  (no %s: runs its default; has %s)", selection.Environment, strings.Join(supports, ", "))
		}
		fmt.Fprintf(out, "  %s %s%s\n", mark, name, note)
	}
	var needed []string
	for _, name := range selection.Starts {
		service := m.Services.Get(name)
		if service != nil && len(service.Processes) == 0 && !slices.Contains(chosen, name) {
			needed = append(needed, name)
		}
	}
	if len(needed) > 0 {
		fmt.Fprintf(out, "Also starts, because chosen apps need them: %s\n", strings.Join(needed, ", "))
	}
}

// SelectCommand chooses what runs on this computer.
var SelectCommand = &cobra.Command{
	Use:   "select",
	Short: "Choose which apps run on this computer, and the environment",
	Long: `Choose which of offload.yml's services and processes run when you start the
project on this computer, and in which environment. Without flags, it shows
the current choice. The choice is kept in .offload/selection.json, which
isn't committed, so every developer chooses for themselves.

Examples:
  offload select --only api,web --env development
  offload select --add worker
  offload select --all`,
	Args:         cobra.NoArgs,
	RunE:         selectMain,
	SilenceUsage: true,
}

// ---------------------------------------------------------------------------
// offload start / stop / status: control apps while the project runs.
// ---------------------------------------------------------------------------

// running is a project that runs, with what's needed to reach it.
type runningProject struct {
	folder   *projectFolder
	manifest *manifest.Manifest
	server   string
	// directory and compose locate the project on the server.
	directory, compose string
}

func openRunning() (*runningProject, error) {
	project, _, err := openRunningPrepared()
	return project, err
}

// openRunningPrepared opens the project that runs, with what's generated to
// run it.
func openRunningPrepared() (*runningProject, *prepared, error) {
	folder, m, err := openManifest()
	if err != nil {
		return nil, nil, err
	}
	if !folder.running() {
		return nil, nil, errors.New("the project isn't running; start it with \"offload up\"")
	}
	server := folder.rememberedServer()
	if server == "" {
		return nil, nil, errors.New("unable to tell which server the project runs on")
	}
	selection, err := loadSelection(folder)
	if err != nil {
		return nil, nil, err
	}
	// Stopping the last app that runs leaves nothing chosen, which is fine
	// while the project runs: the project is described with all its apps,
	// so that they can be started again (and their ports shared).
	if selection.Only != nil && len(selection.Only) == 0 {
		selection.Only = nil
	}
	prepared, err := prepare(folder, m, server, selection)
	if err != nil {
		return nil, nil, err
	}
	return &runningProject{
		folder: folder, manifest: m, server: server,
		directory: prepared.plan.RemoteDirectory, compose: prepared.plan.ComposeFile,
	}, prepared, nil
}

// sandboxOf returns the service that runs a process, or "".
func sandboxOf(m *manifest.Manifest, name string) string {
	for _, service := range m.Services.Enabled() {
		for _, process := range service.Processes {
			if process.Name == name {
				return service.Name
			}
		}
	}
	return ""
}

// script returns a shell script that runs in the project's folder on the
// server. Names are validated by the manifest, so they're safe in shell
// words.
func (p *runningProject) script(lines ...string) string {
	return "set -e\ncd " + remoteDirectory(p.directory) + "\ncompose() { docker compose -f " + shellQuote(p.compose) + " \"$@\"; }\n" +
		"processes() { service=$1; shift; compose exec -T --user \"$(owner \"$service\")\" \"$service\" /workspace/" + stack.ToolsDir + "/" + stack.Supervisor.Name +
		" --log-file /dev/null process \"$@\" --use-uds --unix-socket " + stack.ProcessesSocket + "; }\n" +
		"running() { [ -n \"$(compose ps -q --status running \"$1\")\" ]; }\n" +
		// The sandbox's processes run as the project folder's owner (as
		// the entrypoint arranges), or as root for services with
		// "user: root", and only that user can use the control socket.
		"owner() { if [ \"$(compose exec -T \"$1\" printenv OFFLOAD_USER 2>/dev/null)\" = root ]; then echo 0:0; else stat -c %u:%g .; fi; }\n" + strings.Join(lines, "\n") + "\n"
}

// remoteDirectory quotes a server folder for a shell, keeping a leading
// "~/" (the server's home folder) working.
func remoteDirectory(directory string) string {
	if rest, ok := strings.CutPrefix(directory, "~/"); ok {
		return `"$HOME"/` + shellQuote(rest)
	}
	return shellQuote(directory)
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// control starts or stops services and processes, and updates the
// selection to match.
func control(command *cobra.Command, names []string, start bool) error {
	out := command.OutOrStdout()
	project, err := openRunning()
	if err != nil {
		return err
	}
	m := project.manifest
	selection, err := loadSelection(project.folder)
	if err != nil {
		return err
	}
	for _, name := range names {
		if m.Services.Get(name) == nil && sandboxOf(m, name) == "" {
			return fmt.Errorf("there's no service or process named %q in offload.yml", name)
		}
	}
	updated := withNames(m, selection, names, start)
	// Starting needs the selection's variables; stopping the last app
	// leaves nothing chosen (an empty list, unlike nil, which is all),
	// which is fine while the project runs.
	resolved := &stack.Resolved{}
	if start || updated.Only == nil || len(updated.Only) > 0 {
		if resolved, err = stack.Resolve(m, updated); err != nil {
			return err
		}
	}
	// Apps that use the ones that change learn what runs now: before
	// starting them (so that they start with it), and once they stopped.
	running := stack.RunningScript(m, resolved.Running(m), names)

	var lines []string
	if start {
		lines = append(lines, running...)
	}
	for _, name := range names {
		sandbox := sandboxOf(m, name)
		switch {
		case sandbox != "" && start:
			variables := strings.Join(resolved.Variables(sandbox), " ")
			lines = append(lines, fmt.Sprintf(
				"if running %[1]s; then processes %[1]s start %[2]s >/dev/null 2>&1 || processes %[1]s get %[2]s >/dev/null; else %[3]s compose up -d %[1]s; fi",
				sandbox, name, variables))
		case sandbox != "":
			// process-compose can report a failure for a process that
			// stopped before its shutdown timeout ("no such process"), so
			// a stop succeeds when the process doesn't run anymore.
			lines = append(lines, fmt.Sprintf(
				"if running %[1]s; then processes %[1]s stop %[2]s >/dev/null 2>&1 || ! processes %[1]s get %[2]s -o json 2>/dev/null | grep -q '\"is_running\": true'; fi",
				sandbox, name))
		case start:
			lines = append(lines, strings.TrimSpace(strings.Join(resolved.Variables(name), " ")+" compose up -d "+name))
		default:
			lines = append(lines, "compose stop "+name)
		}
	}
	if !start {
		lines = append(lines, running...)
	}
	ctx, cancel := context.WithTimeout(command.Context(), 5*time.Minute)
	defer cancel()
	if _, err := remote.Run(ctx, project.server, project.script(lines...)); err != nil {
		return err
	}
	if err := saveSelection(project.folder, updated); err != nil {
		return err
	}
	verb := "Stopped"
	if start {
		verb = "Started"
	}
	fmt.Fprintf(out, "%s %s %s.\n", okMark, verb, strings.Join(names, ", "))
	return nil
}

// StartCommand starts services or processes of a running project.
var StartCommand = &cobra.Command{
	Use:   "start <name>...",
	Short: "Start services or apps of the running project",
	Long: `Start services or processes (apps in a sandbox) of the project that runs from
this folder, without restarting the rest. They're also chosen to run on
later starts (see "offload select").`,
	Args:         cobra.MinimumNArgs(1),
	RunE:         recorded(func(command *cobra.Command, names []string) error { return control(command, names, true) }, always),
	SilenceUsage: true,
}

// StopCommand stops services or processes of a running project.
var StopCommand = &cobra.Command{
	Use:   "stop <name>...",
	Short: "Stop services or apps of the running project",
	Long: `Stop services or processes (apps in a sandbox) of the project that runs from
this folder, leaving the rest running. They're also left out of later starts
(see "offload select"). To stop the whole project, use "offload down".`,
	Args:         cobra.MinimumNArgs(1),
	RunE:         recorded(func(command *cobra.Command, names []string) error { return control(command, names, false) }, always),
	SilenceUsage: true,
}

// jsonState is the state of a service or process.
type jsonState struct {
	Name string `json:"name"`
	// Kind is "service" or "process".
	Kind string `json:"kind"`
	// Service is the sandbox that runs a process.
	Service string `json:"service,omitempty"`
	// State is "running", "starting", "stopped", "exited", or "failed"
	// (its install failed, so it can't start).
	State    string `json:"state"`
	Selected bool   `json:"selected"`
	// Problem is why it can't start: the end of a failed install's output.
	Problem string `json:"problem,omitempty"`
}

// jsonStatus is the output of "offload status --json".
type jsonStatus struct {
	Running     bool        `json:"running"`
	Environment string      `json:"environment,omitempty"`
	Items       []jsonState `json:"items"`
}

var statusConfiguration struct {
	json bool
}

func statusMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	status, err := projectStatus(command.Context())
	if err != nil {
		if statusConfiguration.json {
			command.SilenceErrors = true
			return jsonFailure(out, err)
		}
		return err
	}
	if statusConfiguration.json {
		return writeJSON(out, status)
	}
	if !status.Running {
		fmt.Fprintln(out, "The project isn't running.")
	}
	for _, item := range status.Items {
		where := ""
		if item.Service != "" {
			where = " (in " + item.Service + ")"
		}
		fmt.Fprintf(out, "  %-9s %s%s\n", item.State, item.Name, where)
	}
	shown := map[string]bool{}
	for _, item := range status.Items {
		owner := item.Name
		if item.Service != "" {
			owner = item.Service
		}
		if item.Problem != "" && !shown[owner] {
			shown[owner] = true
			fmt.Fprintf(out, "\n%s's install failed, so its apps can't start. It ended with:\n%s\n", owner, indent(item.Problem))
		}
	}
	return nil
}

// projectStatus reports what runs in the project in the current folder,
// app by app. It only reads: from the server, when the project runs.
func projectStatus(ctx context.Context) (*jsonStatus, error) {
	folder, m, err := openManifest()
	if err != nil {
		return nil, err
	}
	selection, err := loadSelection(folder)
	if err != nil {
		return nil, err
	}
	resolved, err := stack.Resolve(m, selection)
	if err != nil {
		return nil, err
	}
	chosen := expand(m, selection.Only)
	status := &jsonStatus{Running: folder.running(), Environment: resolved.Environment, Items: []jsonState{}}
	services, processes, problems := map[string]string{}, map[string]string{}, map[string]string{}
	if status.Running {
		project, err := openRunning()
		if err != nil {
			return nil, err
		}
		lines := []string{"echo '@@ compose'", "compose ps -a --format json"}
		for _, service := range m.Services.Enabled() {
			if service.Install != "" {
				lines = append(lines, fmt.Sprintf("if [ -f %[1]s ]; then echo '@@ failed %[2]s'; cat %[1]s; fi",
					shellQuote(stack.Home+"/.offload-install-failed-"+service.Name), service.Name))
			}
			if len(service.Processes) > 0 {
				lines = append(lines, fmt.Sprintf("if running %[1]s; then echo '@@ processes %[1]s'; processes %[1]s list -o json 2>/dev/null || true; fi", service.Name))
			}
		}
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		result, err := remote.Run(ctx, project.server, project.script(lines...))
		if err != nil {
			return nil, err
		}
		services, processes, problems = parseStatus(result.Output)
	}
	for _, service := range m.Services.Enabled() {
		state := "stopped"
		if status.Running {
			state = orState(services[service.Name])
		}
		problem := problems[service.Name]
		if problem != "" && state != "running" {
			state = "failed"
		}
		if len(service.Processes) == 0 {
			status.Items = append(status.Items, jsonState{Name: service.Name, Kind: "service", State: state,
				Selected: slices.Contains(chosen, service.Name), Problem: problem})
			continue
		}
		for _, process := range service.Processes {
			processState := "stopped"
			if state == "running" {
				processState = orState(processes[process.Name])
			}
			item := jsonState{Name: process.Name, Kind: "process", Service: service.Name,
				State: processState, Selected: slices.Contains(chosen, process.Name)}
			if state == "failed" && item.Selected {
				item.State, item.Problem = "failed", problem
			}
			status.Items = append(status.Items, item)
		}
	}
	return status, nil
}

func orState(state string) string {
	if state == "" {
		return "stopped"
	}
	return state
}

// parseStatus reads the status script's output: sections that start with
// "@@ compose" ("docker compose ps --format json": one object per line, or
// an array in older versions), "@@ failed <service>" (the end of a failed
// install's output), and "@@ processes <service>" (process-compose's list).
func parseStatus(output string) (services, processes, problems map[string]string) {
	services, processes, problems = map[string]string{}, map[string]string{}, map[string]string{}
	type section struct{ kind, service, body string }
	var sections []*section
	for _, line := range strings.SplitAfter(output, "\n") {
		if header, ok := strings.CutPrefix(line, "@@ "); ok {
			kind, service, _ := strings.Cut(strings.TrimSpace(header), " ")
			sections = append(sections, &section{kind: kind, service: service})
		} else if len(sections) > 0 {
			sections[len(sections)-1].body += line
		}
	}
	type container struct {
		Service string `json:"Service"`
		State   string `json:"State"`
		Health  string `json:"Health"`
	}
	record := func(c container) {
		switch {
		case c.State == "running" && c.Health == "starting":
			services[c.Service] = "starting"
		case c.State == "running":
			services[c.Service] = "running"
		case c.State == "exited" || c.State == "dead":
			services[c.Service] = "exited"
		case c.State == "restarting" || c.State == "created":
			services[c.Service] = "starting"
		default:
			services[c.Service] = "stopped"
		}
	}
	for _, current := range sections {
		body := strings.TrimSpace(current.body)
		switch current.kind {
		case "compose":
			var list []container
			if json.Unmarshal([]byte(body), &list) == nil {
				for _, c := range list {
					record(c)
				}
				continue
			}
			scanner := bufio.NewScanner(strings.NewReader(body))
			for scanner.Scan() {
				var c container
				if json.Unmarshal(scanner.Bytes(), &c) == nil && c.Service != "" {
					record(c)
				}
			}
		case "failed":
			if body == "" {
				body = "(no output)"
			}
			problems[current.service] = body
		case "processes":
			var list []struct {
				Name      string `json:"name"`
				Status    string `json:"status"`
				IsRunning bool   `json:"is_running"`
				// IsReady is "Ready" once a process with a health check
				// passes it.
				IsReady       string `json:"is_ready"`
				HasReadyProbe bool   `json:"has_ready_probe"`
			}
			if json.Unmarshal([]byte(body), &list) != nil {
				continue
			}
			for _, process := range list {
				switch {
				case process.IsRunning && process.HasReadyProbe && process.IsReady != "Ready":
					processes[process.Name] = "starting"
				case process.IsRunning:
					processes[process.Name] = "running"
				case process.Status == "Pending" || process.Status == "Restarting" || process.Status == "Launching":
					processes[process.Name] = "starting"
				case process.Status == "Error" || process.Status == "Failed":
					processes[process.Name] = "exited"
				default:
					processes[process.Name] = "stopped"
				}
			}
		}
	}
	return services, processes, problems
}

// StatusCommand shows what runs.
var StatusCommand = &cobra.Command{
	Use:          "status",
	Short:        "Show which services and apps of the project are running",
	Args:         cobra.NoArgs,
	RunE:         statusMain,
	SilenceUsage: true,
}

func init() {
	flags := SelectCommand.Flags()
	flags.StringSliceVar(&selectConfiguration.only, "only", nil, "Run only these services and apps (comma-separated)")
	flags.BoolVar(&selectConfiguration.all, "all", false, "Run everything")
	flags.BoolVar(&selectConfiguration.none, "none", false, "Run nothing until apps are chosen")
	flags.StringSliceVar(&selectConfiguration.add, "add", nil, "Also run these")
	flags.StringSliceVar(&selectConfiguration.remove, "remove", nil, "Stop running these")
	flags.StringVar(&selectConfiguration.environment, "env", "", "The environment to run in (empty for the default)")
	flags.BoolVar(&selectConfiguration.json, "json", false, "Print machine-readable output")
	StatusCommand.Flags().BoolVar(&statusConfiguration.json, "json", false, "Print machine-readable output")
}
