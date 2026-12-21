// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package docs embeds the guides that Offload also gives to agents, so that
// they read the same reference as developers.
package docs

import _ "embed"

// RunningProjects is the guide to running projects: offload.yml, how the
// server runs a project, detection, and the generated files.
//
//go:embed running-projects.md
var RunningProjects string
