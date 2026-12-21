// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package configure runs the developer's own Claude Code, confined to one
// job: proposing a valid elsehost.yaml for the project. Claude Code can read
// the project (except secrets) and call Elsehost's tools; it can't run
// commands, reach the network, or write files. It runs with the developer's
// own Anthropic API key, never with a Claude subscription (see key.go).
package configure

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// AgentName is the agent's name in Claude Code.
const AgentName = "offload-configurator"

// AgentPrompt is the agent's instructions.
//
//go:embed agent.md
var AgentPrompt string

// requiredFlags are the Claude Code flags that the run depends on, so that a
// version without one of them is refused instead of run unconfined.
var requiredFlags = []string{
	"--print", "--output-format", "--verbose", "--restricted", "--tools", "--allowedTools",
	"--disallowedTools", "--strict-mcp-config", "--mcp-config", "--permission-prompts",
	"--settings", "--disable-slash-commands", "--no-session-persistence", "--agents", "--agent",
	"--max-budget-usd",
}

// readTools are Claude Code's built-in tools that the agent may use.
var readTools = []string{"Read", "Glob", "Grep"}

// deniedReads keep secrets, history, dependencies, and build output away
// from the agent (and from the model). Offload gives it env variables'
// names itself, without their values.
var deniedReads = []string{
	".env", ".env.*", "**/.env", "**/.env.*", "**/*.pem", "**/*.key", "**/*.p12", "**/*.pfx",
	"**/id_rsa*", "**/id_ecdsa*", "**/id_ed25519*", "**/.npmrc", "**/.pypirc", "**/.netrc",
	"**/*.tfstate", "**/credentials*", "**/secrets*",
	".git/**", "**/node_modules/**", "**/dist/**", "**/build/**", "**/.next/**", "**/target/**",
	"**/.venv/**", "**/vendor/**", ".elsehost/home/**", ".elsehost/proposal.*", ".offload/home/**", ".offload/proposal.*",
}

// deniedTools are tools that --restricted already removes, denied again so
// that no setting can bring them back.
var deniedTools = []string{
	"Bash", "PowerShell", "Write", "Edit", "MultiEdit", "NotebookEdit", "WebFetch", "WebSearch",
	"Task", "Agent", "Skill", "TodoWrite",
}

// Claude is an installed Claude Code.
type Claude struct {
	Path    string `json:"path"`
	Version string `json:"version"`
}

// ErrNotFound means that Claude Code isn't installed where Offload looks.
var ErrNotFound = errors.New("Claude Code isn't installed (https://claude.com/claude-code); install it and sign in by running \"claude\" once")

// Find locates Claude Code: at path if it's given, or else on PATH and in
// its usual install locations, and checks that it supports every flag that
// the run needs.
func Find(ctx context.Context, path string) (*Claude, error) {
	if path == "" {
		path = lookPath()
		if path == "" {
			return nil, ErrNotFound
		}
	}
	probe, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	help, err := exec.CommandContext(probe, path, "--help").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("unable to run Claude Code at %s: %w", path, err)
	}
	var missing []string
	for _, flag := range requiredFlags {
		if !strings.Contains(string(help), flag) {
			missing = append(missing, flag)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("this version of Claude Code doesn't support %s, which Elsehost needs to keep it read-only; update it (claude update)", strings.Join(missing, ", "))
	}
	version, _ := exec.CommandContext(probe, path, "--version").Output()
	return &Claude{Path: path, Version: strings.TrimSpace(strings.SplitN(string(version), "\n", 2)[0])}, nil
}

// lookPath finds claude on PATH or in its usual install locations.
func lookPath() string {
	if path, err := exec.LookPath("claude"); err == nil {
		return path
	}
	home, _ := os.UserHomeDir()
	for _, candidate := range []string{
		filepath.Join(home, ".local", "bin", "claude"),
		filepath.Join(home, ".claude", "local", "claude"),
		"/opt/homebrew/bin/claude",
		"/usr/local/bin/claude",
		filepath.Join(home, ".npm-global", "bin", "claude"),
	} {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return ""
}

// Options configure a run.
type Options struct {
	// Claude is the Claude Code to run.
	Claude *Claude
	// Directory is the project folder.
	Directory string
	// Offload is the Offload executable that serves the tools.
	Offload string
	// Answers are the developer's answers to an earlier run's questions.
	Answers []string
	// Timeout ends the run; zero means 15 minutes.
	Timeout time.Duration
	// Budget, if set, caps the run's spending in US dollars.
	Budget float64
	// Model, if set, chooses the model.
	Model string
	// APIKey is the developer's Anthropic API key, from ParseAPIKey.
	APIKey string
}

// Result summarizes a finished run.
type Result struct {
	CostUSD float64 `json:"costUSD,omitempty"`
	Turns   int     `json:"turns,omitempty"`
}

// prompt is the run's task. The project's facts come from get_context.
func prompt(answers []string) string {
	text := "Configure this project for Elsehost: propose a valid elsehost.yaml, following your instructions."
	if len(answers) > 0 {
		text += "\n\nThe developer answered your earlier questions:\n- " + strings.Join(answers, "\n- ")
	}
	return text
}

// Arguments returns the confined Claude Code command line.
func Arguments(options *Options) ([]string, error) {
	mcpConfig, err := json.Marshal(map[string]any{"mcpServers": map[string]any{
		ServerName: map[string]any{
			"type":    "stdio",
			"command": options.Offload,
			"args":    []string{"mcp", "configure", "--project", options.Directory},
		},
	}})
	if err != nil {
		return nil, err
	}
	deny := make([]string, 0, len(deniedReads))
	for _, pattern := range deniedReads {
		deny = append(deny, "Read(./"+strings.TrimPrefix(pattern, "./")+")")
	}
	settings, err := json.Marshal(map[string]any{"permissions": map[string]any{"deny": deny}})
	if err != nil {
		return nil, err
	}
	allowed := append([]string{}, readTools...)
	for _, tool := range []string{ToolContext, ToolValidate, ToolPropose} {
		allowed = append(allowed, toolNamePrefix+tool)
	}
	agents, err := json.Marshal(map[string]any{AgentName: map[string]any{
		"description": "Proposes a valid elsehost.yaml for the project, read-only.",
		"prompt":      AgentPrompt,
		"tools":       allowed,
	}})
	if err != nil {
		return nil, err
	}

	arguments := []string{
		"--print", prompt(options.Answers),
		"--output-format", "stream-json", "--verbose",
		// No tool that runs commands or code, no network, no user, project,
		// or local settings, file tools confined to the project.
		"--restricted",
		"--tools", strings.Join(readTools, ","),
		"--allowedTools", strings.Join(allowed, ","),
		"--disallowedTools", strings.Join(deniedTools, ","),
		// Only Offload's tools, and nothing that would ask for permission.
		"--strict-mcp-config", "--mcp-config", string(mcpConfig),
		"--permission-prompts", "none",
		"--settings", string(settings),
		"--disable-slash-commands",
		"--no-session-persistence",
		"--agents", string(agents), "--agent", AgentName,
	}
	if options.Budget > 0 {
		arguments = append(arguments, "--max-budget-usd", fmt.Sprintf("%.2f", options.Budget))
	}
	if options.Model != "" {
		arguments = append(arguments, "--model", options.Model)
	}
	return arguments, nil
}

// Run runs Claude Code and reports its activity as events. It returns when
// Claude Code exits, the timeout passes, or ctx is canceled.
func Run(ctx context.Context, options *Options, emit func(Event)) (*Result, error) {
	arguments, err := Arguments(options)
	if err != nil {
		return nil, err
	}
	timeout := options.Timeout
	if timeout == 0 {
		timeout = 15 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if options.APIKey == "" {
		return nil, ErrNoAPIKey
	}
	command := exec.CommandContext(ctx, options.Claude.Path, arguments...)
	command.Dir = options.Directory
	command.Env = environment(os.Environ(), options.APIKey)
	command.Stdin = nil
	stopTree(command)
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr strings.Builder
	command.Stderr = &limitedWriter{builder: &stderr, limit: 8 << 10}
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("unable to start Claude Code: %w", err)
	}

	translator := newTranslator(options.Directory)
	emit(Event{Kind: KindStarted, Title: "Claude Code " + options.Claude.Version + " is configuring the project (read-only)"})
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for scanner.Scan() {
		for _, event := range translator.translate(scanner.Bytes()) {
			emit(event)
		}
	}
	waitErr := command.Wait()

	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, fmt.Errorf("the run took longer than %s and was stopped", timeout)
	case ctx.Err() != nil:
		return nil, context.Canceled
	case translator.failure != "":
		return nil, errors.New(translator.failure)
	case waitErr != nil:
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = waitErr.Error()
		}
		return nil, fmt.Errorf("Claude Code failed: %s", message)
	}
	return &translator.result, nil
}

// limitedWriter keeps the start of a stream.
type limitedWriter struct {
	builder *strings.Builder
	limit   int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if room := w.limit - w.builder.Len(); room > 0 {
		if len(p) > room {
			w.builder.Write(p[:room])
		} else {
			w.builder.Write(p)
		}
	}
	return len(p), nil
}
