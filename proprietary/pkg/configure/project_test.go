// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package configure

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeProjectBackend answers the project tools.
type fakeProjectBackend struct {
	fakeBackend
	validated []string
}

func (b *fakeProjectBackend) Validate(content []byte) *Validation {
	b.validated = append(b.validated, string(content))
	return b.fakeBackend.Validate(content)
}

func (b *fakeProjectBackend) Selection() (any, error) {
	return map[string]any{"environment": "test"}, nil
}

func (b *fakeProjectBackend) Status(context.Context) (any, error) {
	return map[string]any{"running": true}, nil
}

// TestProjectToolsOnlyRead offers tools that read, marked as such, and
// none that start, stop, or change anything.
func TestProjectToolsOnlyRead(t *testing.T) {
	backend := &fakeProjectBackend{}
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := NewProjectServer(backend, "test").Connect(ctx, serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s isn't marked read-only", tool.Name)
		}
	}
	slices.Sort(names)
	if want := []string{ToolContext, ToolSelection, ToolStatus, ToolValidate}; !slices.Equal(names, want) {
		t.Errorf("tools are %v, want %v", names, want)
	}

	// Without a manifest, the project's own is checked.
	if result := call(t, session, ToolValidate, map[string]any{}); result.IsError {
		t.Fatalf("validation failed: %v", result.Content)
	}
	if result := call(t, session, ToolValidate, map[string]any{"manifest": "version: 1"}); result.IsError {
		t.Fatalf("validation failed: %v", result.Content)
	}
	if !slices.Equal(backend.validated, []string{"", "version: 1"}) {
		t.Errorf("validated %q", backend.validated)
	}

	result := call(t, session, ToolSelection, nil)
	data, _ := json.Marshal(result.StructuredContent)
	if string(data) != `{"result":{"environment":"test"}}` {
		t.Errorf("selection %s", data)
	}
}
