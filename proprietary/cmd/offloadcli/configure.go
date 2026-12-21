// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/rocketbyte/elsehost-cli/pkg/mutagen"
	"github.com/rocketbyte/elsehost-cli/proprietary/docs"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/configure"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/manifest"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/stack"
)

// ---------------------------------------------------------------------------
// Backend: the work behind the agent's tools, on local files only. Nothing
// here connects to the server or runs project code.
// ---------------------------------------------------------------------------

// configureBackend implements configure.Backend for a project folder.
type configureBackend struct {
	directory string
}

// envFileNames are env files whose variable names (never values) are given
// to the agent.
var envFileNames = []string{".env", ".env.example", ".env.sample", ".env.local", ".env.development", ".env.defaults"}

// commonDevPorts are ports that development servers often use, checked so
// that the agent avoids local ports that are taken.
var commonDevPorts = []int{3000, 3001, 4000, 4200, 5000, 5173, 5174, 5432, 6379, 8000, 8080, 8081, 8888, 9000}

func (b *configureBackend) Context() (*configure.Context, error) {
	folder, err := openProject(b.directory)
	if err != nil {
		return nil, err
	}
	inUse := func(port int) bool { return port > 0 && port <= 65535 && localPortInUse(uint16(port)) }
	report, draft, content, err := scaffold(b.directory, inUse, false)
	if err != nil {
		return nil, err
	}
	result := &configure.Context{
		Project:   filepath.Base(b.directory),
		Guide:     docs.RunningProjects,
		Detection: toJSONDraft(report, draft, content),
	}
	if err := json.Unmarshal(manifest.Schema, &result.Schema); err != nil {
		return nil, err
	}
	if folder.kind == fileManifest {
		result.Manifest = string(folder.content)
	}
	folders := []string{"."}
	for _, app := range report.Apps {
		folders = append(folders, app.Path)
	}
	result.EnvVariables = envVariableNames(b.directory, folders)
	for _, port := range commonDevPorts {
		if inUse(port) {
			result.TakenLocalPorts = append(result.TakenLocalPorts, port)
		}
	}
	return result, nil
}

func (b *configureBackend) Validate(content []byte) *configure.Validation {
	validation := &configure.Validation{Problems: []manifest.Problem{}, Warnings: []string{}, Commands: []configure.Command{}}
	m, err := manifest.Parse(content)
	if err == nil {
		var folder *projectFolder
		if folder, err = openProject(b.directory); err == nil {
			// The same generation as a dry run, without the server.
			_, err = prepare(folder, m, "server", stack.Selection{})
		}
	}
	if err != nil {
		if problems := manifest.Problems(err); len(problems) > 0 {
			validation.Problems = problems
		} else {
			validation.Problems = []manifest.Problem{{Message: err.Error()}}
		}
		return validation
	}
	validation.Valid = true
	validation.Commands = manifestCommands(m)
	validation.Warnings = secretWarnings(m)
	return validation
}

func (b *configureBackend) Propose(proposal *configure.Proposal, validation *configure.Validation) error {
	info := proposalInfo{
		Summary:    strings.TrimSpace(proposal.Summary),
		Questions:  proposal.Questions,
		Validation: validation,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339),
		Base:       manifestDigest(b.directory),
	}
	if info.Questions == nil {
		info.Questions = []string{}
	}
	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(b.directory, stack.Dir), 0o755); err != nil {
		return err
	}
	// Keep the proposal out of version control even before "offload up"
	// first writes .elsehost/.
	gitignore := filepath.Join(b.directory, stack.Gitignore)
	if _, err := os.Stat(gitignore); errors.Is(err, os.ErrNotExist) {
		if err := writeFileAtomic(gitignore, []byte(stack.GitignoreContent), 0o644); err != nil {
			return err
		}
	}
	if err := writeFileAtomic(filepath.Join(b.directory, stack.ProposalFile), []byte(proposal.Manifest), 0o644); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(b.directory, stack.ProposalInfoFile), data, 0o644)
}

// proposalInfo is what's saved with a proposal.
type proposalInfo struct {
	Summary    string                `json:"summary"`
	Questions  []string              `json:"questions"`
	Validation *configure.Validation `json:"validation"`
	CreatedAt  string                `json:"createdAt"`
	// Base is the digest of offload.yml when the proposal was made, or
	// empty if there wasn't one, so that applying it over later edits can
	// be refused.
	Base string `json:"base"`
}

// manifestDigest returns the digest of the project's manifest, or "".
func manifestDigest(directory string) string {
	name, err := manifest.Find(directory)
	if err != nil {
		return ""
	}
	content, err := os.ReadFile(filepath.Join(directory, name))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// envKeyPattern matches a variable assignment in an env file.
var envKeyPattern = regexp.MustCompile(`^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=`)

// envVariableNames returns the variable names in the env files of folders,
// by file. Values are never read into the result.
func envVariableNames(directory string, folders []string) map[string][]string {
	names := map[string][]string{}
	for _, folder := range folders {
		for _, file := range envFileNames {
			relative := filepath.ToSlash(filepath.Join(folder, file))
			handle, err := os.Open(filepath.Join(directory, filepath.FromSlash(relative)))
			if err != nil {
				continue
			}
			var keys []string
			scanner := bufio.NewScanner(io.LimitReader(handle, 1<<20))
			for scanner.Scan() {
				if match := envKeyPattern.FindStringSubmatch(scanner.Text()); match != nil {
					keys = appendUnique(keys, match[1])
				}
			}
			handle.Close()
			if len(keys) > 0 {
				names[relative] = keys
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	return names
}

func appendUnique(items []string, value string) []string {
	for _, item := range items {
		if item == value {
			return items
		}
	}
	return append(items, value)
}

// manifestCommands lists the commands a manifest runs, and where.
func manifestCommands(m *manifest.Manifest) []configure.Command {
	commands := []configure.Command{}
	add := func(field, where, run string) {
		if strings.TrimSpace(run) != "" {
			commands = append(commands, configure.Command{Field: field, Where: where, Run: run})
		}
	}
	for _, phase := range []struct {
		name  string
		hooks []manifest.Hook
	}{
		{"before_start", m.Hooks.BeforeStart}, {"after_start", m.Hooks.AfterStart},
		{"before_stop", m.Hooks.BeforeStop}, {"after_stop", m.Hooks.AfterStop},
	} {
		for i, hook := range phase.hooks {
			where := "server"
			if hook.Local {
				where = "local"
			}
			add(fmt.Sprintf("hooks.%s[%d]", phase.name, i), where, hook.Run)
		}
	}
	for _, service := range m.Services.Enabled() {
		prefix := "services." + service.Name + "."
		add(prefix+"install", "container", service.Install)
		for i, step := range service.Before {
			add(fmt.Sprintf("%sbefore[%d]", prefix, i), "container", step)
		}
		add(prefix+"script", "container", service.Script)
		for _, process := range service.Processes {
			add(prefix+"processes."+process.Name, "container", process.Command)
			if process.Healthcheck != nil {
				add(prefix+"processes."+process.Name+".healthcheck", "container", process.Healthcheck.Test)
			}
		}
		add(prefix+"command", "container", service.Command)
		if service.Healthcheck != nil {
			add(prefix+"healthcheck", "container", service.Healthcheck.Test)
		}
	}
	return commands
}

// secretNamePattern matches variable names that usually hold secrets.
var secretNamePattern = regexp.MustCompile(`(?i)(secret|token|api_?key|private|password|passwd|credential|auth)`)

// secretValuePattern matches well-known credential formats.
var secretValuePattern = regexp.MustCompile(`^(sk-|sk_live_|rk_live_|ghp_|gho_|github_pat_|xox[abprs]-|AKIA|AIza|glpat-|-----BEGIN)`)

// secretWarnings flags values in the manifest that look like real
// secrets, which belong in an env file.
func secretWarnings(m *manifest.Manifest) []string {
	warnings := []string{}
	for _, set := range m.EnvSets() {
		for _, key := range sortedKeys(set.Env) {
			value := set.Env[key]
			if secretValuePattern.MatchString(value) || (secretNamePattern.MatchString(key) && len(value) >= 20) {
				warnings = append(warnings, fmt.Sprintf("%s.%s looks like a real secret; move it to an env file and reference it with env_file", set.Path, key))
			}
		}
	}
	return warnings
}

// ---------------------------------------------------------------------------
// offload configure
// ---------------------------------------------------------------------------

// configureConfiguration stores configuration for the configure command.
var configureConfiguration struct {
	yes     bool
	json    bool
	claude  string
	answers []string
	budget  float64
	model   string
	timeout time.Duration
	force   bool

	apiKeyFile  string
	apiKeyStdin bool
}

// consentText explains what a run does, before the developer agrees.
const consentText = `Elsehost will ask your Claude Code to propose an elsehost.yaml for this project.

  - It reads the project's files, except secrets (.env files and keys),
    .git, dependencies, and build output.
  - It can't run commands, use the network, or change files: it can only
    propose a file, which you review and apply yourself.
  - Nothing runs on your server or in containers.
  - It uses your Anthropic API key, and its usage is billed to your
    Anthropic account. The key goes only to Claude Code, for this run.
`

func configureMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	options := &configureConfiguration
	if options.json {
		command.SilenceErrors = true
	}
	fail := func(err error) error {
		if options.json {
			writeEvent(out, configure.Event{Kind: configure.KindError, Title: err.Error(), Failed: true})
		}
		return err
	}

	folder, err := openWorkingProject()
	if err != nil {
		return fail(err)
	}
	if folder.kind == fileSession {
		return fail(errors.New("" + manifest.DisplayName + " is a session-format project file; switch to a manifest first (\"eh init --force\")"))
	}
	ctx, stop := signal.NotifyContext(command.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if options.apiKeyStdin && !options.yes {
		return fail(errors.New("pass --yes with --api-key-stdin: standard input carries the key, so it can't answer"))
	}
	text, given, err := readSecret(command.InOrStdin(), options.apiKeyFile, options.apiKeyStdin, "Anthropic API key", "--api-key-file or --api-key-stdin")
	if err != nil {
		return fail(err)
	}
	if !given {
		return fail(configure.ErrNoAPIKey)
	}
	apiKey, err := configure.ParseAPIKey(text)
	if err != nil {
		return fail(err)
	}
	claude, err := configure.Find(ctx, options.claude)
	if err != nil {
		return fail(err)
	}
	if !options.yes {
		if options.json {
			return fail(errors.New("pass --yes to agree to the run"))
		}
		fmt.Fprint(out, consentText)
		fmt.Fprint(out, "\nContinue? [y/N] ")
		answer, _ := bufio.NewReader(command.InOrStdin()).ReadString('\n')
		if !strings.EqualFold(strings.TrimSpace(answer), "y") && !strings.EqualFold(strings.TrimSpace(answer), "yes") {
			return errors.New("canceled")
		}
		fmt.Fprintln(out)
	}
	executable, err := os.Executable()
	if err != nil {
		return fail(fmt.Errorf("unable to find the offload executable: %w", err))
	}
	removeProposal(folder.directory)

	emit := func(event configure.Event) {
		if options.json {
			writeEvent(out, event)
		} else {
			printEvent(out, event)
		}
	}
	_, err = configure.Run(ctx, &configure.Options{
		Claude:    claude,
		Directory: folder.directory,
		Offload:   executable,
		Answers:   options.answers,
		Timeout:   options.timeout,
		Budget:    options.budget,
		Model:     options.model,
		APIKey:    apiKey,
	}, emit)
	if errors.Is(err, context.Canceled) {
		// A canceled run leaves nothing behind.
		removeProposal(folder.directory)
		return fail(errors.New("canceled; nothing was changed"))
	}
	if err != nil {
		return fail(err)
	}
	if _, err := os.Stat(filepath.Join(folder.directory, stack.ProposalFile)); err != nil {
		return fail(errors.New("Claude Code finished without proposing an " + manifest.DisplayName + ""))
	}
	if !options.json {
		fmt.Fprintln(out, "\nReview the proposal with: eh configure show")
		fmt.Fprintln(out, "Then apply it with: eh configure apply (or discard it: eh configure discard)")
	}
	return nil
}

// writeEvent writes an event as a JSON line.
func writeEvent(out io.Writer, event configure.Event) {
	event.V = configure.EventVersion
	data, _ := json.Marshal(event)
	fmt.Fprintf(out, "%s\n", data)
}

// printEvent writes an event as a readable line.
func printEvent(out io.Writer, event configure.Event) {
	mark := map[string]string{
		configure.KindStarted: "→", configure.KindContext: "•", configure.KindRead: "•",
		configure.KindSearch: "•", configure.KindValidate: okMark, configure.KindNote: " ",
		configure.KindProposal: okMark, configure.KindFinished: okMark, configure.KindError: errorMark,
	}[event.Kind]
	if event.Failed {
		mark = warningMark
		if event.Kind == configure.KindError {
			mark = errorMark
		}
	}
	fmt.Fprintf(out, "  %s %s\n", mark, event.Title)
	if event.Detail != "" {
		for _, line := range strings.Split(event.Detail, "\n") {
			fmt.Fprintf(out, "      %s\n", line)
		}
	}
}

// removeProposal deletes a saved proposal.
func removeProposal(directory string) {
	os.Remove(filepath.Join(directory, stack.ProposalFile))
	os.Remove(filepath.Join(directory, stack.ProposalInfoFile))
}

// jsonProposal is the JSON output of "offload configure show".
type jsonProposal struct {
	Proposal string `json:"proposal"`
	// Current is the current offload.yml, or empty if there isn't one.
	Current string `json:"current"`
	proposalInfo
	// Stale indicates that offload.yml changed after the proposal was made.
	Stale bool `json:"stale"`
}

// loadProposal reads the saved proposal.
func loadProposal(folder *projectFolder) (*jsonProposal, error) {
	content, err := os.ReadFile(folder.path(stack.ProposalFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("there's no proposal; create one with \"eh configure\"")
	} else if err != nil {
		return nil, err
	}
	result := &jsonProposal{Proposal: string(content)}
	if data, err := os.ReadFile(folder.path(stack.ProposalInfoFile)); err == nil {
		if err := json.Unmarshal(data, &result.proposalInfo); err != nil {
			return nil, fmt.Errorf("unable to read %s: %w", stack.ProposalInfoFile, err)
		}
	}
	if folder.kind == fileManifest || folder.kind == fileSession {
		result.Current = string(folder.content)
	}
	result.Stale = result.Base != manifestDigest(folder.directory)
	return result, nil
}

func configureShowMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	folder, err := openWorkingProject()
	if err != nil {
		return err
	}
	proposal, err := loadProposal(folder)
	if err != nil {
		if configureConfiguration.json {
			command.SilenceErrors = true
			return jsonFailure(out, err)
		}
		return err
	}
	if configureConfiguration.json {
		return writeJSON(out, proposal)
	}
	fmt.Fprintf(out, "--- proposed %s ---\n%s---\n", manifest.DisplayName, proposal.Proposal)
	if proposal.Summary != "" {
		fmt.Fprintf(out, "\nSummary:\n%s\n", indent(proposal.Summary))
	}
	if proposal.Validation != nil && len(proposal.Validation.Commands) > 0 {
		fmt.Fprintln(out, "\nCommands it runs:")
		for _, run := range proposal.Validation.Commands {
			fmt.Fprintf(out, "  [%s] %s: %s\n", run.Where, run.Field, run.Run)
		}
	}
	if proposal.Validation != nil {
		for _, warning := range proposal.Validation.Warnings {
			fmt.Fprintf(out, "  %s %s\n", warningMark, warning)
		}
	}
	if len(proposal.Questions) > 0 {
		fmt.Fprintln(out, "\nQuestions (answer with: eh configure --answer \"...\"):")
		for _, question := range proposal.Questions {
			fmt.Fprintf(out, "  - %s\n", question)
		}
	}
	if proposal.Stale {
		fmt.Fprintf(out, "\n%s %s changed after this proposal was made.\n", warningMark, manifest.DisplayName)
	}
	return nil
}

// indent indents every line of text.
func indent(text string) string {
	return "  " + strings.ReplaceAll(strings.TrimSpace(text), "\n", "\n  ")
}

func configureApplyMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	folder, err := openWorkingProject()
	if err != nil {
		return err
	}
	proposal, err := loadProposal(folder)
	if err != nil {
		return err
	}
	if proposal.Stale && !configureConfiguration.force {
		return fmt.Errorf("%s changed after the proposal was made; review it again (\"eh configure show\"), or pass --force", manifest.DisplayName)
	}
	// The proposal was valid when it was made; check it against the project
	// as it is now.
	if validation := (&configureBackend{directory: folder.directory}).Validate([]byte(proposal.Proposal)); !validation.Valid {
		printProblems(command.ErrOrStderr(), &manifest.Error{Problems: validation.Problems})
		return errors.New("the proposal no longer validates; create a new one with \"eh configure\"")
	}
	if folder.kind != fileMissing {
		if err := writeFileAtomic(folder.file+".bak", folder.content, 0o644); err != nil {
			return err
		}
	}
	if err := writeFileAtomic(folder.file, []byte(proposal.Proposal), 0o644); err != nil {
		return err
	}
	removeProposal(folder.directory)
	if folder.kind != fileMissing {
		fmt.Fprintf(out, "Applied the proposal to %s (the previous one is in %s.bak).\n", manifest.DisplayName, manifest.DisplayName)
	} else {
		fmt.Fprintf(out, "Created %s from the proposal.\n", manifest.DisplayName)
	}
	fmt.Fprintln(out, "Start the project when you're ready: eh up")
	return nil
}

func configureDiscardMain(command *cobra.Command, _ []string) error {
	folder, err := openWorkingProject()
	if err != nil {
		return err
	}
	removeProposal(folder.directory)
	fmt.Fprintln(command.OutOrStdout(), "Discarded the proposal.")
	return nil
}

func configureCheckMain(command *cobra.Command, _ []string) error {
	out := command.OutOrStdout()
	claude, err := configure.Find(command.Context(), configureConfiguration.claude)
	if configureConfiguration.json {
		command.SilenceErrors = true
		type check struct {
			Available bool              `json:"available"`
			Claude    *configure.Claude `json:"claude,omitempty"`
			Problem   string            `json:"problem,omitempty"`
		}
		result := check{Available: err == nil, Claude: claude}
		if err != nil {
			result.Problem = err.Error()
		}
		return writeJSON(out, result)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Claude Code %s at %s can configure projects.\n", claude.Version, claude.Path)
	return nil
}

// ConfigureCommand is the configure command.
var ConfigureCommand = &cobra.Command{
	Use:   "configure",
	Short: "Ask your Claude Code to propose an " + manifest.DisplayName + " for this project",
	Long: `Ask your installed Claude Code to propose an elsehost.yaml for the project in
the current folder, read-only.

Claude Code reads the project (except secrets, .git, dependencies, and build
output) and Elsehost's guide, and checks its file with the same validation as
a dry run. It can't run commands, use the network, or change files, and
nothing runs on the server. Review the proposal with "eh configure
show", then apply or discard it.

It runs with your own Anthropic API key, never your Claude subscription, as
Anthropic asks of products that use Claude. Usage is billed to your Anthropic
account; --budget caps a run. Create a key at
https://console.anthropic.com/settings/keys and pass it with --api-key-file
or --api-key-stdin. It's given only to Claude Code, for this run.`,
	Args:         cobra.NoArgs,
	RunE:         configureMain,
	SilenceUsage: true,
}

var configureShowCommand = &cobra.Command{
	Use:          "show",
	Short:        "Show the proposed " + manifest.DisplayName + ", the commands it runs, and questions",
	Args:         cobra.NoArgs,
	RunE:         configureShowMain,
	SilenceUsage: true,
}

var configureApplyCommand = &cobra.Command{
	Use:          "apply",
	Short:        "Write the proposal to " + manifest.DisplayName + " (keeping " + manifest.DisplayName + ".bak), without starting anything",
	Args:         cobra.NoArgs,
	RunE:         configureApplyMain,
	SilenceUsage: true,
}

var configureDiscardCommand = &cobra.Command{
	Use:          "discard",
	Short:        "Discard the proposal",
	Args:         cobra.NoArgs,
	RunE:         configureDiscardMain,
	SilenceUsage: true,
}

var configureCheckCommand = &cobra.Command{
	Use:          "check",
	Short:        "Check that Claude Code is installed and supports configuring projects",
	Args:         cobra.NoArgs,
	RunE:         configureCheckMain,
	SilenceUsage: true,
}

// ---------------------------------------------------------------------------
// offload mcp configure (hidden): serves the agent's tools to Claude Code.
// ---------------------------------------------------------------------------

var mcpConfiguration struct {
	project string
}

// MCPCommand serves Offload's tools to agents over MCP.
var MCPCommand = &cobra.Command{
	Use:   "mcp",
	Short: "Serve Elsehost's tools to agents over MCP",
	Args:  cobra.NoArgs,
}

// mcpProjectCommand serves the project tools, for agents that developers
// connect to Offload (such as "claude mcp add offload -- offload mcp
// project").
var mcpProjectCommand = &cobra.Command{
	Use:   "project",
	Short: "Serve read-only tools for this project's " + manifest.DisplayName + ", over stdio",
	Long: `Serve tools that let an agent read the elsehost.yaml guide and schema, see what
Elsehost detects, validate elsehost.yaml, and see what's chosen to run and how
it's doing. The tools only read: they never start, stop, or change anything.

Connect it to Claude Code with:

  claude mcp add offload -- eh mcp project`,
	Args: cobra.NoArgs,
	RunE: func(command *cobra.Command, _ []string) error {
		directory, err := filepath.Abs(mcpConfiguration.project)
		if err != nil {
			return err
		}
		// The tools read the project in the working folder, as Offload's
		// commands do.
		if err := os.Chdir(directory); err != nil {
			return err
		}
		return configure.ServeProject(command.Context(), &projectBackend{configureBackend{directory: directory}}, mutagen.Version)
	},
	SilenceUsage: true,
}

// projectBackend implements configure.ProjectBackend for a project folder.
type projectBackend struct {
	configureBackend
}

// Validate checks content, or the project's offload.yml when it's empty.
func (b *projectBackend) Validate(content []byte) *configure.Validation {
	if len(content) == 0 {
		folder, err := openProject(b.directory)
		if err != nil || folder.kind != fileManifest {
			return &configure.Validation{Problems: []manifest.Problem{{Message: "the project has no " + manifest.DisplayName + "; create one with \"eh init\""}},
				Warnings: []string{}, Commands: []configure.Command{}}
		}
		content = folder.content
	}
	return b.configureBackend.Validate(content)
}

func (b *projectBackend) Selection() (any, error) {
	folder, m, err := openManifest()
	if err != nil {
		return nil, err
	}
	selection, err := loadSelection(folder)
	if err != nil {
		return nil, err
	}
	return describeSelection(m, selection)
}

func (b *projectBackend) Status(ctx context.Context) (any, error) {
	return projectStatus(ctx)
}

var mcpConfigureCommand = &cobra.Command{
	Use:    "configure",
	Short:  "Serve the tools that propose an " + manifest.DisplayName + ", over stdio",
	Hidden: true,
	Args:   cobra.NoArgs,
	RunE: func(command *cobra.Command, _ []string) error {
		directory, err := filepath.Abs(mcpConfiguration.project)
		if err != nil {
			return err
		}
		return configure.Serve(command.Context(), &configureBackend{directory: directory}, mutagen.Version)
	},
	SilenceUsage: true,
}

func init() {
	flags := ConfigureCommand.PersistentFlags()
	flags.BoolVar(&configureConfiguration.json, "json", false, "Print machine-readable output (events as JSON lines)")
	flags.StringVar(&configureConfiguration.claude, "claude", "", "Path to Claude Code (default: found on PATH)")
	own := ConfigureCommand.Flags()
	own.BoolVarP(&configureConfiguration.yes, "yes", "y", false, "Agree to the run without asking")
	own.StringArrayVar(&configureConfiguration.answers, "answer", nil, "An answer to the previous proposal's questions (repeatable)")
	own.Float64Var(&configureConfiguration.budget, "budget", 0, "Stop when the run has spent this many US dollars")
	own.StringVar(&configureConfiguration.model, "model", "", "The model to use (default: Claude Code's)")
	own.DurationVar(&configureConfiguration.timeout, "timeout", 15*time.Minute, "Stop the run after this long")
	own.StringVar(&configureConfiguration.apiKeyFile, "api-key-file", "", "Use the Anthropic API key in this file")
	own.BoolVar(&configureConfiguration.apiKeyStdin, "api-key-stdin", false, "Read the Anthropic API key from standard input (needs --yes)")
	configureApplyCommand.Flags().BoolVar(&configureConfiguration.force, "force", false, "Apply even if "+manifest.DisplayName+" changed after the proposal")
	ConfigureCommand.AddCommand(configureShowCommand, configureApplyCommand, configureDiscardCommand, configureCheckCommand)

	mcpConfigureCommand.Flags().StringVar(&mcpConfiguration.project, "project", ".", "The project folder")
	mcpProjectCommand.Flags().StringVar(&mcpConfiguration.project, "project", ".", "The project folder")
	MCPCommand.AddCommand(mcpConfigureCommand, mcpProjectCommand)
}
