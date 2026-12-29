// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package autoconfig

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/compose"
	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/stack"
)

func TestNewPlanGeneratedComposeFile(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "shop")
	plan := mustPlan(t, "services:\n  web:\n    image: node:22\n    volumes: [\"..:/workspace\"]\n    ports: [\"127.0.0.1:3000:3000\"]\n", Options{
		Server:           "homelab",
		ProjectDirectory: directory,
		ComposeFile:      ".offload/compose.yaml",
		ExtraIgnores:     []string{"/.offload/home", "/api/target"},
		ProjectRoot:      "..",
	})
	if len(plan.Warnings) != 0 {
		t.Errorf("unexpected warnings: %v", plan.Warnings)
	}
	rendered := string(plan.Render())
	for _, expected := range []string{
		"docker compose -f .offload/compose.yaml up -d --build --remove-orphans",
		"'/.offload/home'", "'/api/target'", "alpha: '..'", "Don't edit it",
	} {
		if !strings.Contains(rendered, expected) {
			t.Errorf("project file doesn't contain %q:\n%s", expected, rendered)
		}
	}
	if IsManaged(plan.Render()) {
		t.Error("generated session file carries the old managed marker")
	}
}

func TestSessionHooksOrder(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "shop")
	localHook := `npm run codegen; echo 'done'`
	plan := mustPlan(t, "services:\n  web:\n    image: node:22\n    ports: [\"127.0.0.1:3000:3000\"]\n", Options{
		Server:           "homelab",
		ProjectDirectory: directory,
		ComposeFile:      ".offload/compose.yaml",
		ProjectRoot:      "..",
		Hooks: []stack.HookStep{
			{Phase: stack.BeforeStart, Script: ".offload/hooks/before_start-1.sh", Command: "./migrate.sh"},
			{Phase: stack.BeforeStart, Local: true, Command: localHook},
			{Phase: stack.AfterStart, Script: ".offload/hooks/after_start-1.sh"},
			{Phase: stack.BeforeStop, Script: ".offload/hooks/before_stop-1.sh"},
			{Phase: stack.AfterStop, Local: true, Command: "notify"},
		},
		Generated: []string{".offload/compose.yaml", ".offload/hooks"},
	})
	hooks := plan.SessionHooks()
	local := localCommand("..", localHook, runtime.GOOS == "windows")
	expect := func(name string, got []string, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
		for i := range want {
			if !strings.HasPrefix(got[i], want[i]) {
				t.Errorf("%s[%d] = %q, want prefix %q", name, i, got[i], want[i])
			}
		}
	}
	expect("beforeCreate", hooks.BeforeCreate, local, `ssh homelab "mkdir -p ~/offload/shop && cd ~/offload/shop && if [ -d .offload ]; then mkdir -p .elsehost; if [ -d .offload/home ] && [ ! -e .elsehost/home ]; then mv .offload/home .elsehost/home; fi; if [ -d .offload/bin ] && [ ! -e .elsehost/bin ]; then mv .offload/bin .elsehost/bin; fi; rm -rf -- .offload; fi && cd ~/offload/shop && rm -rf -- .offload/compose.yaml .offload/hooks"`)
	expect("afterCreate", hooks.AfterCreate,
		`ssh homelab "cd ~/offload/shop && sh .offload/hooks/before_start-1.sh"`,
		`ssh homelab "cd ~/offload/shop && docker compose -f .offload/compose.yaml up -d --build --remove-orphans"`,
		`ssh homelab "cd ~/offload/shop && sh .offload/hooks/after_start-1.sh"`)
	expect("beforeTerminate", hooks.BeforeTerminate,
		`ssh homelab "cd ~/offload/shop && sh .offload/hooks/before_stop-1.sh" || echo`,
		`ssh homelab "docker ps -aq --filter label=dev.offload.share --filter label=dev.offload.project=shop | xargs docker rm -f`,
		`ssh homelab "if [ -f ~/offload/shop/.offload/compose.yaml ]`)
	if len(hooks.AfterTerminate) != 1 || !strings.Contains(hooks.AfterTerminate[0], "|| echo") {
		t.Errorf("afterTerminate = %q", hooks.AfterTerminate)
	}
	if !strings.Contains(string(plan.Render()), "afterTerminate:") {
		t.Error("rendered file lacks afterTerminate")
	}
	if want := `cd .. && sh -c 'npm run codegen; echo '\''done'\'''`; runtime.GOOS != "windows" && local != want {
		t.Errorf("local hook command is %q, want %q", local, want)
	}
}

func TestLocalHookRunsFromProjectRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	project := t.TempDir()
	sessionDir := filepath.Join(project, ".offload")
	if err := os.Mkdir(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	command := exec.Command("/bin/sh", "-c", localCommand("..", `pwd > where.txt; echo "it's" >> where.txt`, false))
	command.Dir = sessionDir
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("hook failed: %v\n%s", err, output)
	}
	content, err := os.ReadFile(filepath.Join(project, "where.txt"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(content)), "\n")
	if len(lines) != 2 || filepath.Base(lines[0]) != filepath.Base(project) || lines[1] != "it's" {
		t.Errorf("hook wrote %q", content)
	}
}

func TestNewPlanRejectsUnsafeHookScripts(t *testing.T) {
	project, err := compose.Parse([]byte("services:\n  web:\n    image: x\n"), func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewPlan(project, Options{
		Server: "homelab", ProjectDirectory: t.TempDir(), ComposeFile: "compose.yaml",
		Hooks: []stack.HookStep{{Phase: stack.AfterStart, Script: "x; rm -rf ~"}},
	})
	if err == nil {
		t.Error("unsafe hook script path accepted")
	}
}

// TestGeneratedPathsAreValidated checks that only plain project paths are
// removed on the server.
func TestGeneratedPathsAreValidated(t *testing.T) {
	for _, path := range []string{"../x", "/etc", "-rf", "a b", "a;b", ".offload/$(x)"} {
		parsed, err := compose.Parse([]byte("services: {}\n"), func(string) (string, bool) { return "", false })
		if err != nil {
			t.Fatal(err)
		}
		_, err = NewPlan(parsed, Options{
			Server:           "homelab",
			ProjectDirectory: filepath.Join(t.TempDir(), "shop"),
			ComposeFile:      "compose.yaml",
			Generated:        []string{path},
		})
		if err == nil {
			t.Errorf("generated path %q was accepted", path)
		}
	}
}

// TestSetupRunsBeforeServices checks that the setup script runs on the
// server once the project is synced, right before the services start, and
// that its path is validated.
func TestSetupRunsBeforeServices(t *testing.T) {
	parsed, err := compose.Parse([]byte("services: {}\n"), func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	options := Options{
		Server:           "homelab",
		ProjectDirectory: filepath.Join(t.TempDir(), "shop"),
		ComposeFile:      "compose.yaml",
		Setup:            ".offload/tools.sh",
	}
	plan, err := NewPlan(parsed, options)
	if err != nil {
		t.Fatal(err)
	}
	after := plan.SessionHooks().AfterCreate
	if len(after) != 2 || after[0] != `ssh homelab "cd ~/offload/shop && sh .offload/tools.sh"` || !strings.Contains(after[1], " up -d ") {
		t.Errorf("afterCreate = %q", after)
	}
	for _, path := range []string{"../x", "/etc/x", "-x", "a;b"} {
		options.Setup = path
		if _, err := NewPlan(parsed, options); err == nil {
			t.Errorf("setup path %q was accepted", path)
		}
	}
}

// TestStopScript checks that the project's own script stops it, when there's
// one, and that its path is validated.
func TestStopScript(t *testing.T) {
	parsed, err := compose.Parse([]byte("services: {}\n"), func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	options := Options{Server: "homelab", ProjectDirectory: filepath.Join(t.TempDir(), "shop"), ComposeFile: "compose.yaml"}
	for script, want := range map[string]string{
		"":                  `ssh homelab "if [ -f ~/offload/shop/compose.yaml ]; then cd ~/offload/shop && docker compose -f compose.yaml down; fi"`,
		".elsehost/stop.sh": `ssh homelab "if [ -f ~/offload/shop/.elsehost/stop.sh ]; then cd ~/offload/shop && sh .elsehost/stop.sh; fi"`,
	} {
		options.StopScript = script
		plan, err := NewPlan(parsed, options)
		if err != nil {
			t.Fatal(err)
		}
		// Cleaning up after a crash uses the start's own connection.
		if after := plan.SessionHooks().AfterCreate; len(after) != 1 || strings.Contains(after[0], "{ nohup sh "+script+" track </dev/null >/dev/null 2>&1 & }") != (script != "") {
			t.Errorf("with %q, starting runs %q", script, after)
		}
		if before := plan.SessionHooks().BeforeTerminate; before[len(before)-1] != want {
			t.Errorf("with %q, stopping runs %q, want %q", script, before[len(before)-1], want)
		}
	}
	for _, path := range []string{"../x", "/etc/x", "-x", "a;b"} {
		options.StopScript = path
		if _, err := NewPlan(parsed, options); err == nil {
			t.Errorf("stop script path %q was accepted", path)
		}
	}
}

// TestSessionHooksKeepServerCaches checks that the first start after the
// rename moves the server's old home and tools into the new folder, with no
// shell variables (the command is in double quotes for ssh).
func TestSessionHooksKeepServerCaches(t *testing.T) {
	plan := mustPlan(t, "services:\n  web:\n    image: node:22\n", Options{
		Server:           "homelab",
		ProjectDirectory: filepath.Join(t.TempDir(), "shop"),
		ComposeFile:      ".elsehost/compose.yaml",
		ProjectRoot:      "..",
		Generated:        []string{".elsehost/compose.yaml"},
	})
	prepare := plan.SessionHooks().BeforeCreate[0]
	for _, want := range []string{
		"if [ -d .offload ]; then mkdir -p .elsehost;",
		"mv .offload/home .elsehost/home",
		"mv .offload/bin .elsehost/bin",
		"rm -rf -- .offload; fi",
	} {
		if !strings.Contains(prepare, want) {
			t.Errorf("the server step %q doesn't contain %q", prepare, want)
		}
	}
	if strings.Contains(prepare, "$") {
		t.Errorf("the server step uses a shell variable: %q", prepare)
	}
	if strings.Index(prepare, "rm -rf -- .offload") > strings.Index(prepare, ".elsehost/compose.yaml") {
		t.Error("the old folder should be handled before generated files are cleared")
	}
}
