// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

// Environments in Nx workspaces. Nx's own way to run an app in an
// environment is a configuration of its serve target ("nx serve api -c
// test"), which also makes Nx load the app's .env.<configuration> file.
// Vite apps whose serve target Nx infers (from @nx/vite/plugin) often have
// no configurations, and choose their settings with Vite's modes instead:
// .env.<mode> files, chosen with --mode. Offload reads both, as they are,
// and records each app's arguments for each environment in offload.yml, so
// that apps run in the environment the developer chooses, and apps that
// don't have it are reported instead of failing.

// nxEnvironments returns the environments an Nx app supports, with the
// arguments for each, the app's default first.
func (d *detector) nxEnvironments(dir string, configurations map[string]json.RawMessage, defaultConfiguration, framework string) (manifest.EnvironmentArgs, string) {
	// A target's configurations: what "nx run app:serve -c <name>" runs.
	if len(configurations) > 0 {
		var names []string
		for name := range configurations {
			if environmentPattern.MatchString(name) {
				names = append(names, name)
			}
		}
		sortEnvironments(names, defaultConfiguration)
		var args manifest.EnvironmentArgs
		for _, name := range names {
			args = append(args, manifest.EnvironmentArg{Name: name, Args: "--configuration=" + name})
		}
		return args, fmt.Sprintf("environments from its target's configurations: %s", strings.Join(names, ", "))
	}

	// Vite's modes, from .env.<mode> files.
	if framework != "vite" {
		return nil, ""
	}
	modes := map[string]string{}
	for _, file := range d.files.files(dir) {
		mode, ok := strings.CutPrefix(path.Base(file), ".env.")
		if !ok || viteIgnoredModes[mode] || strings.HasSuffix(mode, ".local") {
			continue
		}
		name := canonicalEnvironment(mode)
		if !environmentPattern.MatchString(name) {
			continue
		}
		// .env.development wins over .env.dev, as Vite's own name.
		if _, taken := modes[name]; !taken || mode == name {
			modes[name] = mode
		}
	}
	if len(modes) == 0 {
		return nil, ""
	}
	// Vite's dev server runs in development mode by default.
	if _, ok := modes["development"]; !ok {
		modes["development"] = ""
	}
	names := make([]string, 0, len(modes))
	for name := range modes {
		names = append(names, name)
	}
	sortEnvironments(names, "development")
	var args manifest.EnvironmentArgs
	var files []string
	for _, name := range names {
		arg := manifest.EnvironmentArg{Name: name}
		if modes[name] != "" {
			arg.Args = "--mode=" + modes[name]
			files = append(files, ".env."+modes[name])
		}
		args = append(args, arg)
	}
	return args, fmt.Sprintf("environments from Vite's mode files: %s", strings.Join(files, ", "))
}

// viteIgnoredModes are .env.<suffix> files that aren't modes.
var viteIgnoredModes = map[string]bool{
	"local": true, "example": true, "sample": true, "template": true, "defaults": true, "default": true, "dist": true, "schema": true,
}

// environmentAliases are short names for common environments.
var environmentAliases = map[string]string{
	"dev": "development", "develop": "development", "prod": "production", "stage": "staging", "stg": "staging",
}

// canonicalEnvironment returns the common name of an environment.
func canonicalEnvironment(name string) string {
	if alias, ok := environmentAliases[strings.ToLower(name)]; ok {
		return alias
	}
	return name
}

// environmentOrder sorts well-known environments from local to live.
var environmentOrder = []string{"development", "local", "test", "e2e", "pr", "preview", "qa", "staging", "uat", "production"}

// sortEnvironments sorts environments with the default first, then
// well-known ones from local to live, then the rest by name.
func sortEnvironments(names []string, defaultName string) {
	rank := func(name string) int {
		if name == defaultName {
			return -1
		}
		if index := slices.Index(environmentOrder, name); index >= 0 {
			return index
		}
		return len(environmentOrder)
	}
	sort.SliceStable(names, func(i, j int) bool {
		if rank(names[i]) != rank(names[j]) {
			return rank(names[i]) < rank(names[j])
		}
		return names[i] < names[j]
	})
}
