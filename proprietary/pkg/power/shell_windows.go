// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package power

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// shell returns the system shell running a command.
func shell(ctx context.Context, command string) *exec.Cmd {
	path := os.Getenv("ComSpec")
	if !filepath.IsAbs(path) {
		path = filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	}
	process := exec.CommandContext(ctx, path)
	// cmd.exe has its own quoting rules: with /s, everything between the
	// outer quotes is the command, exactly as it was written.
	process.SysProcAttr = &syscall.SysProcAttr{CmdLine: `/d /s /c "` + command + `"`, HideWindow: true}
	return process
}
