// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"encoding/json"
	"strings"
)

// runnerTask is how a task runner starts an app: "turbo run <task>
// --filter=<project>", or "nx run <project>:<task>".
//
// Task runners run the tasks that an app's task depends on (such as building
// the workspace libraries it imports, "^build") before it. When several apps
// start at once, each run would build the same libraries at the same time,
// into the same folders. A sandbox instead runs those tasks once, in one run
// that sees every app, and then starts each app without them (Turborepo's
// --only, Nx's --excludeTaskDependencies).
type runnerTask struct {
	// tool is "turbo" or "nx".
	tool string
	// exec runs the tool through the package manager, such as "pnpm exec".
	exec    string
	project string
	task    string
	// deps are the tasks that the task depends on: "^build" for a task of
	// the app's dependencies, or "codegen" for one of the app itself.
	deps []string
	// known indicates whether deps are known and can run ahead of the app:
	// none of them is long-running (such as a library's watch mode, which
	// has to keep running next to the app) or of a particular project.
	known bool
}

// parseDependsOn reads a dependsOn list: strings ("^build", "codegen") or,
// in Nx, objects ({"target": "build", "dependencies": true}). It reports
// whether every entry has one of those forms.
func parseDependsOn(raw json.RawMessage) ([]string, bool) {
	if len(raw) == 0 {
		return nil, true
	}
	var entries []json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return nil, false
	}
	var deps []string
	for _, entry := range entries {
		var name string
		if json.Unmarshal(entry, &name) == nil {
			// Turborepo 1 listed environment variables as "$NAME".
			if strings.HasPrefix(name, "$") {
				continue
			}
			bare := strings.TrimPrefix(name, "^")
			if bare == "" || strings.ContainsAny(bare, "#:*{}") {
				return nil, false
			}
			deps = appendMissing(deps, name)
			continue
		}
		var object struct {
			Target       string `json:"target"`
			Dependencies bool   `json:"dependencies"`
			Projects     any    `json:"projects"`
			Params       any    `json:"params"`
		}
		if json.Unmarshal(entry, &object) != nil || object.Target == "" || object.Projects != nil ||
			object.Params != nil || strings.ContainsAny(object.Target, "#:*{}") {
			return nil, false
		}
		if object.Dependencies {
			deps = appendMissing(deps, "^"+object.Target)
		} else {
			deps = appendMissing(deps, object.Target)
		}
	}
	return deps, true
}

// turboConfig is the part of turbo.json that describes tasks.
type turboConfig struct {
	Tasks    map[string]turboTask `json:"tasks"`
	Pipeline map[string]turboTask `json:"pipeline"`
}

type turboTask struct {
	DependsOn  json.RawMessage `json:"dependsOn"`
	Persistent bool            `json:"persistent"`
}

// turboDependencies returns the tasks that a package's task depends on in
// turbo.json, and whether they can run ahead of it.
func (d *detector) turboDependencies(packageName, task string) ([]string, bool) {
	data, ok := d.files.read("turbo.json")
	if !ok {
		return nil, false
	}
	var config turboConfig
	if json.Unmarshal(stripJSONComments(data), &config) != nil {
		return nil, false
	}
	tasks := config.Tasks
	if tasks == nil {
		tasks = config.Pipeline
	}
	lookup := func(name string) (turboTask, bool) {
		if definition, ok := tasks[packageName+"#"+name]; ok {
			return definition, true
		}
		definition, ok := tasks[name]
		return definition, ok
	}
	definition, ok := lookup(task)
	if !ok {
		return nil, false
	}
	deps, ok := parseDependsOn(definition.DependsOn)
	if !ok {
		return nil, false
	}
	for _, dep := range deps {
		// A long-running dependency (such as a library's own dev task) has
		// to keep running next to the app. Package-specific definitions
		// ("lib#build") of other packages aren't looked at, so they're
		// assumed to match the general one.
		if definition, ok := tasks[strings.TrimPrefix(dep, "^")]; !ok || definition.Persistent {
			return nil, false
		}
	}
	return deps, true
}

// nxTarget is the part of an Nx target default that describes ordering.
type nxTarget struct {
	DependsOn  json.RawMessage `json:"dependsOn"`
	Continuous bool            `json:"continuous"`
}

// nxDependencies returns the targets that a project's target depends on,
// from project.json or else nx.json's targetDefaults (by target name, then
// executor), and whether they can run ahead of it.
func (d *detector) nxDependencies(own json.RawMessage, target, executor string) ([]string, bool) {
	var config struct {
		TargetDefaults map[string]nxTarget `json:"targetDefaults"`
	}
	if data, ok := d.files.read("nx.json"); ok {
		if json.Unmarshal(stripJSONComments(data), &config) != nil {
			return nil, false
		}
	}
	raw := own
	if len(raw) == 0 {
		if defaults, ok := config.TargetDefaults[target]; ok {
			raw = defaults.DependsOn
		} else if defaults, ok := config.TargetDefaults[executor]; ok && executor != "" {
			raw = defaults.DependsOn
		}
	}
	deps, ok := parseDependsOn(raw)
	if !ok {
		return nil, false
	}
	for _, dep := range deps {
		if config.TargetDefaults[strings.TrimPrefix(dep, "^")].Continuous {
			return nil, false
		}
	}
	return deps, true
}
