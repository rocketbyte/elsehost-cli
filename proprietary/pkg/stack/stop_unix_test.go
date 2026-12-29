// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

//go:build !windows

package stack

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestStopScript runs the script against a stand-in docker, whose containers
// and volumes are files.
func TestStopScript(t *testing.T) {
	project, bin, state := t.TempDir(), t.TempDir(), t.TempDir()
	first, second := strings.Repeat("0a1b2c3d", 8), strings.Repeat("1", 64)
	foreign, busy := strings.Repeat("e", 64), strings.Repeat("f", 64)
	writeFile(t, filepath.Join(bin, "docker"), `#!/bin/sh
cd "`+state+`" || exit
case "$*" in
  *"ps --all"*) [ ! -f mounts ] || echo c1 ;;
  *" down "*) [ ! -f fails ] || exit 3; rm -f mounts ;;
  inspect*) cat mounts ;;
  "volume rm "*) [ "$3" != "`+busy+`" ] || exit 1; grep -qx "$3" mounts 2>/dev/null && exit 1; rm "volumes/$3" ;;
  "volume inspect "*) [ -f "volumes/$3" ] ;;
  "image prune "*) echo "$*" >pruned ;;
esac
`, 0o755)
	writeFile(t, filepath.Join(project, StopScript), string(stopScript(ComposeFile, "shop")), 0o644)
	run := func(arguments ...string) error {
		t.Helper()
		command := exec.Command("sh", append([]string{StopScript}, arguments...)...)
		command.Dir = project
		command.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
		output, err := command.CombinedOutput()
		if len(output) > 0 {
			t.Errorf("unexpected output:\n%s", output)
		}
		return err
	}
	// start creates containers that use a named volume and unnamed ones.
	start := func(volumes ...string) {
		t.Helper()
		volumes = append(volumes, "shop_db-data")
		for _, volume := range volumes {
			writeFile(t, filepath.Join(state, "volumes", volume), "", 0o644)
		}
		writeFile(t, filepath.Join(state, "mounts"), strings.Join(volumes, "\n")+"\n\n", 0o644)
	}
	expect := func(when string, want ...string) {
		t.Helper()
		entries, _ := os.ReadDir(filepath.Join(state, "volumes"))
		var got []string
		for _, entry := range entries {
			got = append(got, entry.Name())
		}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s, the volumes are %q, want %q", when, got, want)
		}
	}
	writeFile(t, filepath.Join(state, "volumes", foreign), "", 0o644)

	start(first)
	if err := run(); err != nil {
		t.Fatal(err)
	}
	expect("after stopping", foreign, "shop_db-data")
	if pruned, _ := os.ReadFile(filepath.Join(state, "pruned")); string(pruned) != "image prune --force --filter label=com.docker.compose.project=shop\n" {
		t.Errorf("replaced images: docker ran %q", pruned)
	}

	// The containers end without the script, and the next start cleans up.
	start(first)
	if err := run(StopScriptTrack); err != nil {
		t.Fatal(err)
	}
	expect("while running", first, foreign, "shop_db-data")
	start(second)
	if err := run(StopScriptTrack); err != nil {
		t.Fatal(err)
	}
	expect("after starting again", second, foreign, "shop_db-data")

	// The containers are gone before stopping.
	os.Remove(filepath.Join(state, "mounts"))
	if err := run(); err != nil {
		t.Fatal(err)
	}
	expect("after containers were removed by hand", foreign, "shop_db-data")

	// Nothing is deleted when stopping fails, and it can be tried again.
	start(first)
	writeFile(t, filepath.Join(state, "fails"), "", 0o644)
	if err := run(); err == nil {
		t.Error("a failed stop succeeded")
	}
	expect("after a failed stop", first, foreign, "shop_db-data")
	os.Remove(filepath.Join(state, "fails"))

	// A volume that can't be deleted yet stays on the list.
	start(first, busy)
	if err := run(); err != nil {
		t.Fatal(err)
	}
	expect("with a volume in use", foreign, busy, "shop_db-data")
	if list, _ := os.ReadFile(filepath.Join(project, Home, ".offload-volumes")); string(list) != busy+"\n" {
		t.Errorf("the list has %q", list)
	}
}

// TestStopContainersScript stops the containers in the project's folder without
// any of its files, and spares a project with the same name elsewhere.
func TestStopContainersScript(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	log := filepath.Join(home, "docker.log")
	listed, mounted := strings.Repeat("a", 64), strings.Repeat("b", 64)
	writeFile(t, filepath.Join(bin, "docker"), `#!/bin/sh
case "$*" in
  "ps "*) [ -n "${NONE:-}" ] || printf 'mine\nother\n' ;;
  "inspect "*working_dir*mine) echo "$HOME/offload/shop/.elsehost" ;;
  "inspect "*working_dir*other) echo "$HOME/offload/shop-2" ;;
  "inspect "*) printf 'shop_db-data\n`+mounted+`\n' ;;
  "network ls "*) echo net ;;
  "volume rm "*) echo "$*" >>"`+log+`"; exit 1 ;;
  *) echo "$*" >>"`+log+`" ;;
esac
`, 0o755)
	writeFile(t, filepath.Join(home, "offload/shop", volumeList()), listed+"\n"+mounted+"\n", 0o644)
	run := func(env ...string) string {
		t.Helper()
		os.Remove(log)
		command := exec.Command("sh", "-s")
		command.Stdin = strings.NewReader("set -u\n" + StopContainersScript("shop", "~/offload/shop"))
		command.Env = append(os.Environ(), append(env, "HOME="+home, "PATH="+bin+":"+os.Getenv("PATH"))...)
		if output, err := command.CombinedOutput(); err != nil || len(output) > 0 {
			t.Errorf("err %v, output:\n%s", err, output)
		}
		logged, _ := os.ReadFile(log)
		return string(logged)
	}
	if got, want := run(), "stop mine\nrm --force mine\nnetwork rm net\nvolume rm "+listed+"\nvolume rm "+mounted+"\n"; got != want {
		t.Errorf("docker ran:\n%s\nwant:\n%s", got, want)
	}
	if got, want := run("NONE=1"), "volume rm "+listed+"\nvolume rm "+mounted+"\n"; got != want {
		t.Errorf("without containers, docker ran:\n%s\nwant:\n%s", got, want)
	}
}

// TestEntrypointPrunesPnpmStore checks that packages nothing uses are deleted
// from pnpm's store after an install, and not when there was nothing to
// install, which keeps starting fast.
func TestEntrypointPrunesPnpmStore(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("runs as a regular user")
	}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("sha256sum isn't installed")
	}
	project := t.TempDir()
	home, log := filepath.Join(project, Home), filepath.Join(project, "pnpm.log")
	writeFile(t, filepath.Join(project, Entrypoint), entrypointScript, 0o755)
	writeFile(t, filepath.Join(home, ".local/bin/pnpm"), "#!/bin/sh\necho \"$*\" >>\""+log+"\"\nexit 1\n", 0o755)
	start := func(install string) {
		t.Helper()
		command := exec.Command("/bin/sh", filepath.Join(project, Entrypoint), "true")
		command.Dir = project
		command.Env = append(os.Environ(), "HOME="+home, "OFFLOAD_SERVICE=web", "OFFLOAD_INSTALL="+install)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("entrypoint failed: %v\n%s", err, output)
		}
	}
	start("true") // There's no store yet.
	if _, err := os.Stat(log); err == nil {
		t.Error("pnpm ran for a project without a store")
	}
	if err := os.MkdirAll(filepath.Join(home, ".local/share/pnpm/store"), 0o755); err != nil {
		t.Fatal(err)
	}
	start("true")
	if _, err := os.Stat(log); err == nil {
		t.Error("pnpm ran when there was nothing to install")
	}
	start("true # changed")
	if logged, _ := os.ReadFile(log); string(logged) != "store prune\n" {
		t.Errorf("pnpm ran %q", logged)
	}
}
