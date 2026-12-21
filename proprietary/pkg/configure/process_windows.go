// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

//go:build windows

package configure

import (
	"os/exec"
	"time"
)

// stopTree stops the command when its context ends.
func stopTree(command *exec.Cmd) {
	command.WaitDelay = 5 * time.Second
}
