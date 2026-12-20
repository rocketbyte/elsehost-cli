// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package configure

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

// Tool names, as the agent sees them (Claude Code prefixes them with
// "mcp__offload__").
const (
	ServerName       = "offload"
	ToolContext      = "get_context"
	ToolValidate     = "validate_manifest"
	ToolPropose      = "propose_manifest"
	toolNamePrefix   = "mcp__" + ServerName + "__"
	maxValidations   = 12
	maxProposals     = 3
	implementationID = "offload-configure"
)

// Context is what the agent needs to know to configure the project.
type Context struct {
	// Project is the project's name.
	Project string `json:"project"`
	// Guide is the guide to offload.yml and to how the server runs
	// projects.
	Guide string `json:"guide"`
	// Schema is offload.yml's JSON Schema, decoded (a json.RawMessage would
	// be described to clients as a byte string).
	Schema map[string]any `json:"schema"`
	// Detection is what Offload's detection found, with its draft.
	Detection any `json:"detection"`
	// Manifest is the current offload.yml, if there is one.
	Manifest string `json:"manifest,omitempty"`
	// EnvVariables are the names (never the values) of variables in the
	// project's env files, by file.
	EnvVariables map[string][]string `json:"envVariables,omitempty"`
	// TakenLocalPorts are common development ports that are in use on this
	// computer, which services shouldn't open at.
	TakenLocalPorts []int `json:"takenLocalPorts,omitempty"`
}

// Validation is the result of validating a candidate offload.yml.
type Validation struct {
	Valid    bool               `json:"valid"`
	Problems []manifest.Problem `json:"problems"`
	Warnings []string           `json:"warnings"`
	// Commands are the commands the file would run, for review.
	Commands []Command `json:"commands"`
	// ValidationsLeft is how many validations the run has left.
	ValidationsLeft int `json:"validationsLeft"`
}

// Command is a command that a manifest runs.
type Command struct {
	// Field is where it's set, such as "services.web.script" or
	// "hooks.before_start[0]".
	Field string `json:"field"`
	// Where is where it runs: "container", "server", or "local".
	Where string `json:"where"`
	Run   string `json:"run"`
}

// Proposal is the agent's proposed offload.yml.
type Proposal struct {
	Manifest  string   `json:"manifest"`
	Summary   string   `json:"summary"`
	Questions []string `json:"questions"`
}

// Backend does the work behind the tools, on local files only.
type Backend interface {
	Context() (*Context, error)
	Validate(content []byte) *Validation
	Propose(proposal *Proposal, validation *Validation) error
}

type validateInput struct {
	Manifest string `json:"manifest" jsonschema:"the complete elsehost.yaml"`
}

type proposeInput struct {
	Manifest  string   `json:"manifest" jsonschema:"the complete elsehost.yaml, as validated"`
	Summary   string   `json:"summary" jsonschema:"what you configured and why, in at most five short lines"`
	Questions []string `json:"questions,omitempty" jsonschema:"questions for the developer, only for what the files can't tell you"`
}

type proposeOutput struct {
	Saved bool `json:"saved"`
}

// limits counts a run's validations and proposals. One MCP server serves
// one run.
type limits struct {
	mutex       sync.Mutex
	validations int
	proposals   int
}

// NewServer creates the MCP server with Offload's configuration tools.
func NewServer(backend Backend, version string) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: implementationID, Version: version}, nil)
	counts := &limits{}

	mcp.AddTool(server, &mcp.Tool{
		Name:        ToolContext,
		Description: "Returns how Elsehost runs projects, the elsehost.yaml guide and schema, what detection found, the current elsehost.yaml, env variable names, and taken local ports. Call it first.",
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, *Context, error) {
		result, err := backend.Context()
		return nil, result, err
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        ToolValidate,
		Description: fmt.Sprintf("Validates a complete elsehost.yaml with the same checks as a dry run, without running anything. Returns problems with field paths and lines, warnings, and the commands it would run. Limited to %d per run.", maxValidations),
	}, func(_ context.Context, _ *mcp.CallToolRequest, input validateInput) (*mcp.CallToolResult, *Validation, error) {
		counts.mutex.Lock()
		if counts.validations >= maxValidations {
			counts.mutex.Unlock()
			return toolError("no validations left in this run: propose your best valid elsehost.yaml, or report what blocks it in a question"), nil, nil
		}
		counts.validations++
		left := maxValidations - counts.validations
		counts.mutex.Unlock()
		validation := backend.Validate([]byte(input.Manifest))
		validation.ValidationsLeft = left
		return nil, validation, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        ToolPropose,
		Description: "Saves the final elsehost.yaml, a short summary, and open questions for the developer to review. Accepts only a file that validates. Stop after it succeeds.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, input proposeInput) (*mcp.CallToolResult, *proposeOutput, error) {
		counts.mutex.Lock()
		if counts.proposals >= maxProposals {
			counts.mutex.Unlock()
			return toolError("no proposals left in this run"), nil, nil
		}
		counts.proposals++
		counts.mutex.Unlock()
		validation := backend.Validate([]byte(input.Manifest))
		if !validation.Valid {
			text, _ := json.Marshal(validation)
			return toolError("the file doesn't validate; fix these problems first: " + string(text)), nil, nil
		}
		proposal := &Proposal{Manifest: input.Manifest, Summary: input.Summary, Questions: input.Questions}
		if err := backend.Propose(proposal, validation); err != nil {
			return nil, nil, err
		}
		return nil, &proposeOutput{Saved: true}, nil
	})
	return server
}

// toolError is a tool result that tells the agent what went wrong.
func toolError(message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: message}}}
}

// Serve serves the tools over stdio until the client disconnects.
func Serve(ctx context.Context, backend Backend, version string) error {
	return NewServer(backend, version).Run(ctx, &mcp.StdioTransport{})
}
