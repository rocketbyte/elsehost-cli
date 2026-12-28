// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package remote

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/rocketbyte/elsehost-cli/pkg/filesystem"
	"github.com/rocketbyte/elsehost-cli/pkg/ssh"
)

const (
	// connectionsDirectory holds the sockets of the connections that Query
	// keeps open, in the data directory.
	connectionsDirectory = "ssh"
	// connectionIdle is how long an unused connection stays open, in
	// seconds: longer than the time between a client's regular checks.
	connectionIdle = "90"
	// maximumSocketPath is the longest socket path every system accepts (104
	// bytes on macOS), less its terminator.
	maximumSocketPath = 103
	// socketNameLength is the length of ssh's names for sockets: a hash of
	// the connection (%C), and the suffix it has while it's being created.
	socketNameLength = 40 + 17
)

// Query is Run for a script that only reads. Clients run these again and
// again to follow a server, so they share one SSH connection, which closes
// when it's unused for a while. A script that changes something uses Run: a
// connection that broke unnoticed can fail a script, and only one that reads
// can always be run again.
func Query(ctx context.Context, server, script string) (*Result, error) {
	directory := connections(server)
	if directory == "" {
		return Run(ctx, server, script)
	}
	open, _ := filepath.Glob(filepath.Join(directory, "*"))
	flags := append(reuseFlags(directory, "auto"), "-o", "ControlPersist="+connectionIdle)
	// The network can change, or the server sleep, while it's open.
	flags = append(flags, ssh.ServerAliveFlags(5, 2)...)
	result, err := run(ctx, server, script, flags...)
	if err != nil && len(open) > 0 && ctx.Err() == nil && Unreachable(err) {
		return Run(ctx, server, script)
	}
	return result, err
}

// QueryDial is Dial through the connection that Query keeps open, if any.
func QueryDial(ctx context.Context, server, address string) (io.ReadWriteCloser, error) {
	if directory := connections(server); directory != "" {
		return dial(ctx, server, address, reuseFlags(directory, "no")...)
	}
	return dial(ctx, server, address)
}

// reuseFlags returns the flags that make ssh use an open connection to the
// same user, address and port. With master "auto" it opens one if needed.
func reuseFlags(directory, master string) []string {
	path := strings.ReplaceAll(directory, "%", "%%") + "/%C"
	return []string{"-o", "ControlMaster=" + master, "-o", `ControlPath="` + path + `"`}
}

// connections returns the folder for connections to server, which only this
// user can open, or nothing if they can't be shared: Windows' ssh doesn't
// support it.
func connections(server string) string {
	if IsLocal(server) || runtime.GOOS == "windows" {
		return ""
	}
	directory, err := filesystem.Mutagen(true, connectionsDirectory)
	if err != nil || len(directory)+1+socketNameLength > maximumSocketPath || strings.ContainsAny(directory, "\"\\") {
		return ""
	}
	if info, err := os.Stat(directory); err != nil || info.Mode().Perm()&0o077 != 0 {
		return ""
	}
	return directory
}
