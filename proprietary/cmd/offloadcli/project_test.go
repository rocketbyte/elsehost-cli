// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/stack"
)

// newProject creates a project folder with files.
func newProject(t *testing.T, files map[string]string) *projectFolder {
	t.Helper()
	directory := filepath.Join(t.TempDir(), "My Shop")
	for name, content := range files {
		path := filepath.Join(directory, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	folder, err := openProject(directory)
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

func TestOpenProjectClassifiesFiles(t *testing.T) {
	tests := map[string]fileKind{
		"":                                       fileMissing,
		"version: 1\nservices: {}\n":             fileManifest,
		"sync:\n  code:\n    alpha: .\n":         fileSession,
		"# offload:managed\nsync:\n  code: {}\n": fileLegacyManaged,
	}
	for content, want := range tests {
		files := map[string]string{}
		if content != "" {
			files[manifest.FileName] = content
		}
		folder := newProject(t, files)
		if folder.kind != want {
			t.Errorf("%q classified as %v, want %v", content, folder.kind, want)
		}
		wantSession := folder.path(stack.SessionFile)
		if want == fileSession || want == fileLegacyManaged {
			wantSession = folder.file
		}
		if folder.sessionFile() != wantSession {
			t.Errorf("%q runs %s", content, folder.sessionFile())
		}
	}
}

const projectManifest = `version: 1
hooks:
  before_start: [./scripts/migrate.sh]
  after_stop: [{local: echo done}]
services:
  web:
    image: node:22-bookworm
    script: npm run dev
    ports: ["3000"]
    env_file: [.env]
    depends_on: [db]
  db:
    image: postgres:17
    ports: ["15432:5432"]
    healthcheck: pg_isready
`

func TestPrepareAndWrite(t *testing.T) {
	folder := newProject(t, map[string]string{manifest.FileName: projectManifest, ".env": "A=1\n", stack.HooksDir + "/old-1.sh": "stale"})
	m, err := manifest.Parse(folder.content)
	if err != nil {
		t.Fatal(err)
	}
	p, err := prepare(folder, m, "homelab", stack.Selection{})
	if err != nil {
		t.Fatal(err)
	}
	if p.plan.ProjectName != "my-shop" || p.plan.RemoteDirectory != "~/offload/my-shop" || len(p.plan.Forwards) != 2 {
		t.Errorf("plan = %+v", p.plan)
	}
	session := string(p.session)
	for _, want := range []string{"alpha: '..'", "sh .offload/hooks/before_start-1.sh", "afterTerminate:", "'/.offload/home'"} {
		if !strings.Contains(session, want) {
			t.Errorf("session file lacks %q:\n%s", want, session)
		}
	}
	if fix := p.portFixes()[15432]; !strings.Contains(fix, `"db"`) || !strings.Contains(fix, `offload ports move 15432`) {
		t.Errorf("port fix = %q", fix)
	}

	if err := p.write(folder); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{stack.SessionFile, stack.ComposeFile, stack.Entrypoint, stack.Gitignore, stack.HooksDir + "/before_start-1.sh"} {
		if exists, _ := fileExists(folder.path(path)); !exists {
			t.Errorf("%s wasn't written", path)
		}
	}
	if exists, _ := fileExists(folder.path(stack.HooksDir + "/old-1.sh")); exists {
		t.Error("stale hook script wasn't removed")
	}
	if server := folder.rememberedServer(); server != "homelab" {
		t.Errorf("remembered server = %q", server)
	}
	if folder.running() {
		t.Error("project reported as running")
	}
}

func TestPrepareReportsMissingFiles(t *testing.T) {
	folder := newProject(t, map[string]string{manifest.FileName: projectManifest})
	m, err := manifest.Parse(folder.content)
	if err != nil {
		t.Fatal(err)
	}
	_, err = prepare(folder, m, "homelab", stack.Selection{})
	problems := manifest.Problems(err)
	if len(problems) != 1 || problems[0].Path != "services.web.env_file[0]" {
		t.Errorf("problems = %v", problems)
	}

	compose := newProject(t, map[string]string{manifest.FileName: "version: 1\ncompose: compose.yaml\n"})
	m, _ = manifest.Parse(compose.content)
	if _, err := prepare(compose, m, "homelab", stack.Selection{}); manifest.Problems(err) == nil {
		t.Errorf("missing Compose file not reported: %v", err)
	}
}

func TestWriteManifestKeepsBackups(t *testing.T) {
	folder := newProject(t, map[string]string{manifest.FileName: projectManifest})
	if err := writeManifest(os.Stderr, folder, []byte("version: 1\ncompose: compose.yaml\n")); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(folder.file + ".bak")
	if err != nil || string(backup) != projectManifest {
		t.Errorf("backup = %q, %v", backup, err)
	}

	legacy := newProject(t, map[string]string{manifest.FileName: "# offload:managed\nsync: {}\n"})
	if err := writeManifest(os.Stderr, legacy, []byte("version: 1\ncompose: compose.yaml\n")); err != nil {
		t.Fatal(err)
	}
	if exists, _ := fileExists(legacy.file + ".bak"); exists {
		t.Error("generated file was backed up")
	}
}
