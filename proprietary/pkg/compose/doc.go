// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package compose reads the subset of the Compose specification that Offload
// needs in order to run a project remotely: which host ports each service
// publishes, which host directories it bind-mounts, and which named volumes
// it mounts. It deliberately does not attempt to be a full Compose
// implementation; anything it doesn't understand is ignored rather than
// rejected, since Docker Compose on the server remains the authority on what
// the file means.
package compose
