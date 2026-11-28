//go:build mutagencli

package daemon

// We only register protocol handlers when building the Mutagen CLI, that way
// Mutagen command line code can be embedded into other tools that might want to
// register their own handlers.

import (
	_ "github.com/rocketbyte/offload-runtime/pkg/forwarding/protocols/docker"
	_ "github.com/rocketbyte/offload-runtime/pkg/forwarding/protocols/local"
	_ "github.com/rocketbyte/offload-runtime/pkg/forwarding/protocols/ssh"
	_ "github.com/rocketbyte/offload-runtime/pkg/synchronization/protocols/docker"
	_ "github.com/rocketbyte/offload-runtime/pkg/synchronization/protocols/local"
	_ "github.com/rocketbyte/offload-runtime/pkg/synchronization/protocols/ssh"
)
