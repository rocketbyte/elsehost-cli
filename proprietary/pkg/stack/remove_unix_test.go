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

// TestRemovalOnlyTouchesTheProject refuses removals of anything but the
// project's own folder.
func TestRemovalOnlyTouchesTheProject(t *testing.T) {
	for _, removal := range []Removal{
		{ProjectName: "shop", Directory: "~/offload"},
		{ProjectName: "shop", Directory: "~/offload/other"},
		{ProjectName: "shop", Directory: "~"},
		{ProjectName: "../x", Directory: "~/offload/../x"},
		{ProjectName: "", Directory: "~/offload/"},
		{ProjectName: "shop", Directory: "~/offload/shop", ComposeFile: "../compose.yaml"},
		{ProjectName: "shop", Directory: "~/offload/shop", ComposeFile: "a b.yaml"},
	} {
		if _, err := removal.RemoveScript("~/offload"); err == nil {
			t.Errorf("%+v was accepted", removal)
		}
		if _, err := removal.ListScript("~/offload"); err == nil {
			t.Errorf("%+v was accepted for listing", removal)
		}
	}
}

// TestRemoveScript deletes what carries the project's label, its folder
// (even files only a container could remove), and its logins, and fails
// when something can't be deleted.
func TestRemoveScript(t *testing.T) {
	home := t.TempDir()
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "docker.log")
	// A fake docker that lists one of each, and logs what it's asked.
	writeFile(t, filepath.Join(bin, "docker"), `#!/bin/sh
echo "$*" >>"`+log+`"
case "$1 $2" in
  "ps -aq") echo c1 ;;
  "volume ls") echo v1 ;;
  "network ls") echo n1 ;;
  "image ls") echo i1; echo i1 ;;
  "volume rm") [ -n "${FAIL_VOLUME:-}" ] && exit 1 ;;
esac
exit 0
`, 0o755)
	folder := filepath.Join(home, "offload", "shop")
	if err := os.MkdirAll(filepath.Join(folder, ".offload", "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(folder, ComposeFile), "name: shop\n", 0o644)
	if err := os.MkdirAll(filepath.Join(home, RegistryCredentialsDir("shop")), 0o700); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(home, "offload", "shop-2")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}

	removal := Removal{ProjectName: "shop", Directory: "~/offload/shop", ComposeFile: ComposeFile}
	run := func(script string, env ...string) (string, error) {
		command := exec.Command("sh", "-c", script)
		command.Env = append(os.Environ(), append([]string{"HOME=" + home, "PATH=" + bin + ":" + os.Getenv("PATH")}, env...)...)
		output, err := command.CombinedOutput()
		return string(output), err
	}

	list, err := removal.ListScript("~/offload")
	if err != nil {
		t.Fatal(err)
	}
	output, err := run(list)
	if err != nil || !strings.Contains(output, "folder ~/offload/shop (") || !strings.Contains(output, "logins ~/.offload-credentials/shop") {
		t.Errorf("list: %v\n%s", err, output)
	}
	if _, err := os.Stat(folder); err != nil {
		t.Fatal("listing removed the folder")
	}

	script, err := removal.RemoveScript("~/offload")
	if err != nil {
		t.Fatal(err)
	}
	if output, err := run(script, "FAIL_VOLUME=1"); err == nil {
		t.Errorf("a volume that couldn't be removed wasn't reported:\n%s", output)
	}
	if output, err := run(script); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	logged, _ := os.ReadFile(log)
	for _, want := range []string{
		"compose -f .elsehost/compose.yaml down --volumes --remove-orphans --timeout 10",
		"ps -aq --filter label=com.docker.compose.project=shop", "rm -f c1",
		"ps -aq --filter label=dev.offload.share --filter label=dev.offload.project=shop",
		"volume rm -f v1", "network rm n1", "rmi -f i1\n",
	} {
		if !strings.Contains(string(logged), want) {
			t.Errorf("docker wasn't asked %q:\n%s", want, logged)
		}
	}
	for _, gone := range []string{folder, filepath.Join(home, RegistryCredentialsDir("shop"))} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s is still there", gone)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("another project's folder was removed")
	}
}
