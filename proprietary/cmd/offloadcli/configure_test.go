// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/configure"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/stack"
)

const validManifest = `version: 1
hooks:
  before_start:
    - local: echo hi
services:
  web:
    image: node:24
    install: npm ci
    script: npm start
    ports: ["3000"]
    env:
      API_TOKEN: sk-abcdefghijklmnopqrstuvwxyz
      LOG_LEVEL: debug
`

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	directory := t.TempDir()
	for name, content := range files {
		path := filepath.Join(directory, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return directory
}

func TestConfigureValidate(t *testing.T) {
	backend := &configureBackend{directory: writeFiles(t, map[string]string{"package.json": "{}"})}
	validation := backend.Validate([]byte(validManifest))
	if !validation.Valid {
		t.Fatalf("problems: %+v", validation.Problems)
	}
	var fields []string
	for _, command := range validation.Commands {
		fields = append(fields, command.Where+" "+command.Field)
	}
	want := []string{"local hooks.before_start[0]", "container services.web.install", "container services.web.script"}
	if !reflect.DeepEqual(fields, want) {
		t.Errorf("commands %v, want %v", fields, want)
	}
	if len(validation.Warnings) != 1 || !strings.Contains(validation.Warnings[0], "API_TOKEN") {
		t.Errorf("warnings %v", validation.Warnings)
	}

	invalid := backend.Validate([]byte("version: 1\nservices:\n  web:\n    image: node:24\n    script: x\n    ports: [\"nope\"]\n"))
	if invalid.Valid || len(invalid.Problems) == 0 || invalid.Problems[0].Line == 0 {
		t.Errorf("invalid manifest: %+v", invalid)
	}
}

func TestEnvVariableNames(t *testing.T) {
	directory := writeFiles(t, map[string]string{
		".env":                  "# comment\nDATABASE_URL=postgres://user:secret@db/app\nexport API_KEY='very-secret'\n",
		"apps/api/.env.example": "PORT=3000\nPORT=3001\n",
	})
	names := envVariableNames(directory, []string{".", "apps/api"})
	want := map[string][]string{".env": {"DATABASE_URL", "API_KEY"}, "apps/api/.env.example": {"PORT"}}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("names %v, want %v", names, want)
	}
}

func TestConfigureProposeAndApply(t *testing.T) {
	directory := writeFiles(t, map[string]string{"package.json": "{}", manifest.FileName: "version: 1\n"})
	backend := &configureBackend{directory: directory}
	proposal := &configure.Proposal{Manifest: validManifest, Summary: "A web app."}
	if err := backend.Propose(proposal, backend.Validate([]byte(validManifest))); err != nil {
		t.Fatal(err)
	}
	folder, err := openProject(directory)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := loadProposal(folder)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Stale || loaded.Summary != "A web app." || loaded.Proposal != validManifest {
		t.Errorf("proposal %+v", loaded)
	}

	// Editing offload.yml after the proposal makes it stale.
	os.WriteFile(filepath.Join(directory, manifest.FileName), []byte("version: 1\nname: edited\n"), 0o644)
	folder, _ = openProject(directory)
	if loaded, _ = loadProposal(folder); !loaded.Stale {
		t.Error("the proposal isn't stale after an edit")
	}

	removeProposal(directory)
	if _, err := os.Stat(filepath.Join(directory, stack.Gitignore)); err != nil {
		t.Errorf("no %s: %v", stack.Gitignore, err)
	}
	for _, file := range []string{stack.ProposalFile, stack.ProposalInfoFile} {
		if _, err := os.Stat(filepath.Join(directory, file)); !os.IsNotExist(err) {
			t.Errorf("%s wasn't removed", file)
		}
	}
}

// TestConfigureToolsOverMCP calls the tools through MCP with the real
// backend, so that their results satisfy the schemas the SDK infers.
func TestConfigureToolsOverMCP(t *testing.T) {
	directory := writeFiles(t, map[string]string{
		"package.json": `{"name":"demo","scripts":{"dev":"vite"}}`,
		".env":         "SECRET=ZQX-CANARY\n",
	})
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := configure.NewServer(&configureBackend{directory: directory}, "test").Connect(ctx, serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for _, call := range []*mcp.CallToolParams{
		{Name: configure.ToolContext, Arguments: map[string]any{}},
		{Name: configure.ToolValidate, Arguments: map[string]any{"manifest": validManifest}},
		{Name: configure.ToolPropose, Arguments: map[string]any{"manifest": validManifest, "summary": "s"}},
	} {
		result, err := session.CallTool(ctx, call)
		if err != nil {
			t.Fatalf("%s: %v", call.Name, err)
		}
		text, _ := json.Marshal(result)
		if result.IsError {
			t.Fatalf("%s failed: %s", call.Name, text)
		}
		if strings.Contains(string(text), "ZQX-CANARY") {
			t.Errorf("%s returned an env value", call.Name)
		}
		if call.Name == configure.ToolContext && !strings.Contains(string(text), `"SECRET"`) {
			t.Errorf("get_context lacks env names: %s", text)
		}
	}
}
