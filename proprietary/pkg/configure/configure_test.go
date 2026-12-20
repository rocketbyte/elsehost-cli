// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package configure

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

// fakeBackend accepts manifests that contain "valid".
type fakeBackend struct {
	proposals []*Proposal
}

func (b *fakeBackend) Context() (*Context, error) {
	return &Context{Project: "demo", Guide: "guide"}, nil
}

func (b *fakeBackend) Validate(content []byte) *Validation {
	if strings.Contains(string(content), "invalid") {
		return &Validation{Problems: []manifest.Problem{{Path: "services.web", Message: "bad"}}}
	}
	return &Validation{Valid: true, Problems: []manifest.Problem{}}
}

func (b *fakeBackend) Propose(proposal *Proposal, _ *Validation) error {
	b.proposals = append(b.proposals, proposal)
	return nil
}

func connect(t *testing.T, backend Backend) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := NewServer(backend, "test").Connect(ctx, serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func call(t *testing.T, session *mcp.ClientSession, name string, arguments map[string]any) *mcp.CallToolResult {
	t.Helper()
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return result
}

func TestToolsAreOnlyOffloads(t *testing.T) {
	session := connect(t, &fakeBackend{})
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if want := []string{ToolContext, ToolPropose, ToolValidate}; !slices.Equal(names, want) {
		t.Errorf("tools are %v, want %v", names, want)
	}
}

func TestValidationsAreLimited(t *testing.T) {
	session := connect(t, &fakeBackend{})
	for i := 0; i < maxValidations; i++ {
		result := call(t, session, ToolValidate, map[string]any{"manifest": "version: 1"})
		if result.IsError {
			t.Fatalf("validation %d refused", i+1)
		}
		var validation Validation
		data, _ := json.Marshal(result.StructuredContent)
		json.Unmarshal(data, &validation)
		if validation.ValidationsLeft != maxValidations-i-1 {
			t.Errorf("validation %d: %d left", i+1, validation.ValidationsLeft)
		}
	}
	if result := call(t, session, ToolValidate, map[string]any{"manifest": "version: 1"}); !result.IsError {
		t.Error("validation beyond the limit was accepted")
	}
}

func TestProposalsMustValidate(t *testing.T) {
	backend := &fakeBackend{}
	session := connect(t, backend)
	if result := call(t, session, ToolPropose, map[string]any{"manifest": "invalid", "summary": "s"}); !result.IsError {
		t.Error("an invalid proposal was accepted")
	}
	if len(backend.proposals) != 0 {
		t.Fatal("an invalid proposal was saved")
	}
	result := call(t, session, ToolPropose, map[string]any{"manifest": "version: 1", "summary": "s", "questions": []string{"q?"}})
	if result.IsError {
		t.Fatalf("a valid proposal was refused: %v", result.Content)
	}
	if len(backend.proposals) != 1 || backend.proposals[0].Questions[0] != "q?" {
		t.Errorf("proposal not saved: %+v", backend.proposals)
	}
}

func TestArgumentsConfineClaude(t *testing.T) {
	arguments, err := Arguments(&Options{Directory: "/p", Offload: "/bin/offload", Budget: 1.5})
	if err != nil {
		t.Fatal(err)
	}
	value := func(flag string) string {
		index := slices.Index(arguments, flag)
		if index < 0 || index+1 >= len(arguments) {
			t.Fatalf("missing %s", flag)
		}
		return arguments[index+1]
	}
	for _, flag := range []string{"--restricted", "--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence"} {
		if !slices.Contains(arguments, flag) {
			t.Errorf("missing %s", flag)
		}
	}
	if got := value("--tools"); got != "Read,Glob,Grep" {
		t.Errorf("--tools %q", got)
	}
	if got := value("--permission-prompts"); got != "none" {
		t.Errorf("--permission-prompts %q", got)
	}
	if got := value("--max-budget-usd"); got != "1.50" {
		t.Errorf("--max-budget-usd %q", got)
	}
	for _, tool := range strings.Split(value("--allowedTools"), ",") {
		if !slices.Contains(readTools, tool) && !strings.HasPrefix(tool, toolNamePrefix) {
			t.Errorf("allowed tool %q", tool)
		}
	}
	for _, tool := range []string{"Bash", "Write", "Edit", "WebFetch"} {
		if !slices.Contains(strings.Split(value("--disallowedTools"), ","), tool) {
			t.Errorf("%s isn't denied", tool)
		}
	}
	var config struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(value("--mcp-config")), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.MCPServers) != 1 || config.MCPServers[ServerName].Command != "/bin/offload" {
		t.Errorf("MCP servers %+v", config.MCPServers)
	}
	if settings := value("--settings"); !strings.Contains(settings, `"Read(./**/.env)"`) || !strings.Contains(settings, `"Read(./.git/**)"`) {
		t.Errorf("settings don't deny secrets: %s", settings)
	}
}

func TestTranslate(t *testing.T) {
	translator := newTranslator("/p")
	lines := []string{
		`{"type":"system","subtype":"init","mcp_servers":[{"name":"offload","status":"connected"}]}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Looking at the project."},{"type":"tool_use","id":"1","name":"mcp__offload__get_context","input":{}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"1","content":"{}"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"2","name":"Read","input":{"file_path":"/p/apps/web/package.json"}},{"type":"tool_use","id":"3","name":"Read","input":{"file_path":"/p/.env"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"2","content":"..."},{"type":"tool_result","tool_use_id":"3","is_error":true,"content":"denied"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"4","name":"mcp__offload__validate_manifest","input":{"manifest":"x"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"4","content":[{"type":"text","text":"{\"valid\":false,\"problems\":[{\"path\":\"services.web.ports[0]\",\"line\":4,\"message\":\"invalid port\"}]}"}]}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"5","name":"mcp__offload__propose_manifest","input":{"manifest":"x","summary":"A sandbox."}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"5","content":"{\"saved\":true}"}]}}`,
		`not json`,
		`{"type":"future_kind"}`,
		`{"type":"result","subtype":"success","num_turns":7,"total_cost_usd":0.12}`,
	}
	var events []Event
	for _, line := range lines {
		events = append(events, translator.translate([]byte(line))...)
	}
	want := []struct {
		kind, title string
		failed      bool
	}{
		{KindNote, "Looking at the project.", false},
		{KindContext, "Reading Elsehost's guide and what detection found", false},
		{KindRead, "Read apps/web/package.json", false},
		{KindRead, "Couldn't read .env", true},
		{KindValidate, "elsehost.yaml has 1 problem", true},
		{KindProposal, "Proposed elsehost.yaml for your review", false},
		{KindFinished, "Claude Code finished", false},
	}
	if len(events) != len(want) {
		t.Fatalf("events: %+v", events)
	}
	for i, event := range events {
		if event.V != EventVersion || event.Kind != want[i].kind || event.Title != want[i].title || event.Failed != want[i].failed {
			t.Errorf("event %d: %+v, want %+v", i, event, want[i])
		}
	}
	if translator.result.Turns != 7 || translator.failure != "" {
		t.Errorf("result %+v, failure %q", translator.result, translator.failure)
	}
}

func TestTranslateFailures(t *testing.T) {
	translator := newTranslator("/p")
	translator.translate([]byte(`{"type":"system","subtype":"init","mcp_servers":[{"name":"offload","status":"failed"}]}`))
	if translator.failure == "" {
		t.Error("a failed MCP server wasn't reported")
	}
	translator = newTranslator("/p")
	events := translator.translate([]byte(`{"type":"result","subtype":"error_max_budget_usd","is_error":true}`))
	if len(events) != 1 || events[0].Kind != KindError || !strings.Contains(translator.failure, "max budget usd") {
		t.Errorf("events %+v, failure %q", events, translator.failure)
	}
}
