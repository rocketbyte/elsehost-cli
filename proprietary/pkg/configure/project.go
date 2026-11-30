// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package configure

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The project server gives any agent (in an editor, or a terminal) what it
// needs to work with a project's offload.yml: the guide and schema, what
// detection finds, validation, and what's chosen to run and how it's doing.
// Its tools only read. Starting, stopping, and changing what runs stay with
// the developer, who runs Offload's commands.

// Project tool names.
const (
	ProjectServerName = "offload-project"
	ToolSelection     = "get_selection"
	ToolStatus        = "get_status"
)

// ProjectBackend does the work behind the project tools. Nothing it does
// changes a file, or starts or stops anything.
type ProjectBackend interface {
	// Context is what the agent needs to write offload.yml.
	Context() (*Context, error)
	// Validate checks offload.yml content, or the project's offload.yml
	// when content is empty, as a dry run does.
	Validate(content []byte) *Validation
	// Selection is what's chosen to run on this computer, and in which
	// environment, with the environments each app supports.
	Selection() (any, error)
	// Status is what runs, app by app (read from the server, when the
	// project runs).
	Status(ctx context.Context) (any, error)
}

type projectValidateInput struct {
	Manifest string `json:"manifest,omitempty" jsonschema:"a complete offload.yml to check; leave it out to check the project's own"`
}

// result wraps a tool's output, which MCP requires to be an object.
type result struct {
	Result any `json:"result"`
}

// NewProjectServer creates the MCP server with the project tools.
func NewProjectServer(backend ProjectBackend, version string) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: ProjectServerName, Version: version}, &mcp.ServerOptions{
		Instructions: "Offload runs this project on a server, as offload.yml describes. Call get_context first: it has the " +
			"offload.yml guide and schema. These tools only read; to start, stop, or choose what runs, tell the developer " +
			"which offload command to run (offload up, offload select, offload start, offload stop, offload down).",
	})
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}

	mcp.AddTool(server, &mcp.Tool{
		Name:        ToolContext,
		Description: "Returns the offload.yml guide and JSON Schema, what Offload's detection finds in the project, the current offload.yml, the names (never values) of variables in env files, and taken local ports.",
		Annotations: readOnly,
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, *Context, error) {
		output, err := backend.Context()
		return nil, output, err
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        ToolValidate,
		Description: "Validates an offload.yml (or the project's own) with the same checks as \"offload up --dry-run\", without running anything. Returns problems with field paths and lines, warnings, and the commands it would run.",
		Annotations: readOnly,
	}, func(_ context.Context, _ *mcp.CallToolRequest, input projectValidateInput) (*mcp.CallToolResult, *Validation, error) {
		return nil, backend.Validate([]byte(input.Manifest)), nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        ToolSelection,
		Description: "Returns which services and apps are chosen to run on this computer, the chosen environment, and the environments each app supports.",
		Annotations: readOnly,
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, *result, error) {
		output, err := backend.Selection()
		if err != nil {
			return nil, nil, err
		}
		return nil, &result{Result: output}, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        ToolStatus,
		Description: "Returns whether the project runs, and the state of each service and app (running, starting, stopped, exited, or failed, with why an install failed).",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, *result, error) {
		output, err := backend.Status(ctx)
		if err != nil {
			return nil, nil, err
		}
		return nil, &result{Result: output}, nil
	})
	return server
}

// ServeProject serves the project tools over stdio until the client
// disconnects.
func ServeProject(ctx context.Context, backend ProjectBackend, version string) error {
	return NewProjectServer(backend, version).Run(ctx, &mcp.StdioTransport{})
}
