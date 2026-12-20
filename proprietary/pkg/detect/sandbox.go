// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

// Sandboxes: apps that aren't dockerized run the way developers run them on
// their own computers, side by side in one container per toolchain (a
// sandbox, like a dev container), rather than in a container each. A
// workspace installs its dependencies once, builds its libraries once, and
// its task runner (Nx or Turborepo) sees every app. Each app is a process of
// the sandbox, with its own folder and settings, and is restarted on its own
// if it exits. Apps with their own Dockerfile and supporting services (such
// as databases) stay separate services next to the sandboxes.

// sandboxName is the name of a project's sandbox when it has only one.
const sandboxName = "dev"

// sandboxGroup is the apps that share a sandbox.
type sandboxGroup struct {
	// key identifies the toolchain: the language and image repository.
	key      string
	language string
	members  []*manifest.Service
}

// sandbox merges the drafted script services of apps that share a toolchain
// into one sandbox service each.
func (r *Report) sandbox(draft *Draft) {
	m := draft.Manifest
	apps := make(map[string]*App, len(r.Apps))
	for i := range r.Apps {
		apps[r.Apps[i].Name] = &r.Apps[i]
	}

	// Group script services by toolchain, in order.
	var groups []*sandboxGroup
	byKey := make(map[string]*sandboxGroup)
	for _, service := range m.Services {
		app := apps[service.Name]
		if app == nil || service.Script == "" || service.Image == "" {
			continue
		}
		repository, _, _ := strings.Cut(service.Image, ":")
		key := app.Language + " " + repository
		group := byKey[key]
		if group == nil {
			group = &sandboxGroup{key: key, language: app.Language}
			byKey[key] = group
			groups = append(groups, group)
		}
		group.members = append(group.members, service)
	}
	install := m.Services.Get(sharedInstallService)
	if install != nil && apps[sharedInstallService] != nil {
		install = nil // an app named "install", not the shared install task
	}

	// A group becomes a sandbox when it has several apps, or when it can
	// take over the workspace's shared install task.
	var sandboxes []*sandboxGroup
	for _, group := range groups {
		if len(group.members) > 1 || (install != nil && dependsOn(group.members[0], sharedInstallService)) {
			sandboxes = append(sandboxes, group)
		}
	}
	if len(sandboxes) == 0 {
		return
	}

	names := make(map[string]bool, len(m.Services))
	for _, service := range m.Services {
		names[service.Name] = true
	}
	replaced := make(map[string]string) // member name -> sandbox name
	for _, group := range sandboxes {
		name := sandboxServiceName(group, len(sandboxes), names)
		names[name] = true
		usesInstall := install != nil && slices.ContainsFunc(group.members, func(member *manifest.Service) bool {
			return dependsOn(member, sharedInstallService)
		})
		separatePorts(draft, group.members, apps)
		sandbox := r.mergeSandbox(draft, name, group, install, usesInstall)
		hoistTasks(draft, sandbox, group.members, apps)
		for _, member := range group.members {
			replaced[member.Name] = name
		}
		if usesInstall {
			replaced[sharedInstallService] = name
		}

		// The sandbox takes the place of its first member.
		var services manifest.Services
		for _, service := range m.Services {
			switch {
			case service == group.members[0]:
				services = append(services, sandbox)
			case slices.Contains(group.members, service):
			case usesInstall && service == install:
			default:
				services = append(services, service)
			}
		}
		m.Services = services
	}

	// Services that depended on merged ones depend on their sandbox.
	for _, service := range m.Services {
		var dependencies []string
		for _, dependency := range service.DependsOn {
			if target, ok := replaced[dependency]; ok {
				dependency = target
			}
			if dependency != service.Name && !slices.Contains(dependencies, dependency) {
				dependencies = append(dependencies, dependency)
			}
		}
		service.DependsOn = dependencies
	}
}

// sandboxServiceName names a sandbox: after its app when it has one, "dev"
// when it's the project's only sandbox, and otherwise after its language.
func sandboxServiceName(group *sandboxGroup, sandboxes int, taken map[string]bool) string {
	var name string
	switch {
	case len(group.members) == 1:
		return group.members[0].Name
	case sandboxes == 1:
		name = sandboxName
	default:
		name = group.language
	}
	for candidate, i := name, 2; ; i++ {
		if !taken[candidate] {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", name, i)
	}
}

// mergeSandbox builds a sandbox service from its members, moving their
// guesses to the sandbox's fields.
func (r *Report) mergeSandbox(draft *Draft, name string, group *sandboxGroup, install *manifest.Service, usesInstall bool) *manifest.Service {
	members := group.members
	sandbox := &manifest.Service{Name: name, Image: newestImage(members)}
	if images := distinctImages(members); len(images) > 1 {
		reason := "the sandbox uses the newest"
		// The version that the workspace root declares is the one its
		// developers agreed on, when an app asks for it.
		if root := r.Workspace; root != nil && root.nodeVersion != 0 && group.language == "node" {
			for _, image := range images {
				if _, tag, _ := strings.Cut(image, ":"); strings.HasPrefix(tag, strconv.Itoa(root.nodeVersion)+"-") || tag == strconv.Itoa(root.nodeVersion) {
					sandbox.Image = image
					reason = fmt.Sprintf("the sandbox uses Node.js %d, from %s", root.nodeVersion, root.nodeSource)
					break
				}
			}
		}
		draft.Guesses["services."+name+".image"] = fmt.Sprintf(
			"the apps ask for %s; %s. Check that every app runs with it", strings.Join(images, ", "), reason)
	}

	// Install once: the workspace's shared install, or each app's own.
	if usesInstall {
		sandbox.Install = install.Install
		sandbox.InstallWatch = install.InstallWatch
		if len(r.Builds) > 0 {
			sandbox.Before = append(sandbox.Before, r.Builds...)
			draft.Guesses["services."+name+".before"] = draft.Guesses["services."+sharedInstallService+".script"]
		}
		delete(draft.Guesses, "services."+sharedInstallService+".script")
	} else {
		var installs []string
		for _, member := range members {
			if member.Install == "" {
				continue
			}
			installs = append(installs, inFolder(member.WorkingDir, member.Install, false))
			for _, file := range member.InstallWatch {
				sandbox.InstallWatch = appendMissing(sandbox.InstallWatch, path.Join(orDot(member.WorkingDir), file))
			}
		}
		sandbox.Install = strings.Join(installs, " && ")
	}
	for _, member := range members {
		for _, step := range member.Before {
			sandbox.Before = append(sandbox.Before, inFolder(member.WorkingDir, step, true))
		}
	}

	// Settings that every app shares belong to the sandbox; the rest are
	// set for each app's process.
	shared := sharedEnv(members)
	if len(shared) > 0 {
		sandbox.Env = shared
	}
	for _, member := range members {
		if len(members) == 1 {
			// A sandbox for one app runs it as its script, from the
			// project root like the rest of the workspace.
			sandbox.Script = inFolder(member.WorkingDir, withEnv(processEnv(member, shared), member.Script), true)
			sandbox.Environments = member.Environments
			moveGuess(draft, member.Name, "script", name, "script")
			for _, port := range member.Ports {
				field := fmt.Sprintf("ports[%d]", len(sandbox.Ports))
				sandbox.Ports = append(sandbox.Ports, port)
				moveGuess(draft, member.Name, "ports", name, field)
			}
		} else {
			// Each app keeps its own folder, variables, and ports, so that
			// they're plain settings rather than part of its command, and
			// its ports open only when it runs.
			process := manifest.Process{
				Name:         member.Name,
				Command:      member.Script,
				Environments: member.Environments,
				Ports:        member.Ports,
			}
			if member.WorkingDir != "" && member.WorkingDir != "." {
				process.WorkingDir = member.WorkingDir
			}
			if env := processEnv(member, shared); len(env) > 0 {
				process.Env = env
			}
			sandbox.Processes = append(sandbox.Processes, process)
			field := "processes." + member.Name
			if !process.IsShort() {
				field += ".command"
			}
			moveGuess(draft, member.Name, "script", name, field)
			for i := range member.Ports {
				moveGuess(draft, member.Name, "ports", name, fmt.Sprintf("processes.%s.ports[%d]", member.Name, i))
			}
		}

		sandbox.EnvFile = appendMissing(sandbox.EnvFile, member.EnvFile...)
		sandbox.Volumes = appendMissing(sandbox.Volumes, member.Volumes...)
		for _, dependency := range member.DependsOn {
			if dependency != sharedInstallService || !usesInstall {
				sandbox.DependsOn = appendMissing(sandbox.DependsOn, dependency)
			}
		}
	}
	return sandbox
}

// separatePorts gives apps that will share a sandbox, and so one network,
// different container ports, where an app's port can be set: with PORT
// (when that's how detection set it) or with the app's port argument.
func separatePorts(draft *Draft, members []*manifest.Service, apps map[string]*App) {
	if len(members) < 2 {
		return
	}
	type entry struct {
		member *manifest.Service
		index  int
		port   manifest.Port
	}
	movable := func(member *manifest.Service, port manifest.Port) bool {
		app := apps[member.Name]
		return member.Env["PORT"] == strconv.Itoa(int(port.Container)) || (app != nil && app.portFlag != "")
	}
	taken := map[uint16]string{}
	var moves []entry
	// Ports that can't be changed keep theirs; the rest take what's left.
	for _, member := range members {
		for index, value := range member.Ports {
			port, err := manifest.ParsePort(value)
			if err != nil {
				continue
			}
			if movable(member, port) {
				moves = append(moves, entry{member, index, port})
				continue
			}
			if owner, used := taken[port.Container]; used {
				draft.Guesses[fmt.Sprintf("services.%s.ports[%d]", member.Name, index)] = fmt.Sprintf(
					"%s also listens on %d in the same sandbox; change one of them, or run them as separate services", owner, port.Container)
			}
			taken[port.Container] = member.Name
		}
	}
	for _, move := range moves {
		port := move.port
		if _, used := taken[port.Container]; !used {
			taken[port.Container] = move.member.Name
			continue
		}
		// Prefer the local port, so that the app listens where it opens.
		next := port.Local
		for _, used := taken[next]; used || next < 1024; _, used = taken[next] {
			next++
		}
		old := port.Container
		taken[next] = move.member.Name
		app := apps[move.member.Name]
		how := "PORT"
		if move.member.Env["PORT"] == strconv.Itoa(int(old)) {
			move.member.Env["PORT"] = strconv.Itoa(int(next))
		}
		if app != nil && app.portFlag != "" {
			move.member.Script += " " + fmt.Sprintf(app.portFlag, next)
			how = strings.TrimSuffix(strings.Split(app.portFlag, "=")[0], "%d")
		}
		port.Container = next
		move.member.Ports[move.index] = port.String()
		key := fmt.Sprintf("services.%s.ports", move.member.Name)
		note := fmt.Sprintf("listens on %d (set with %s), since another app in the sandbox uses %d", next, how, old)
		// A note that the local port moved no longer applies: the app now
		// listens where it opens.
		var kept []string
		for _, part := range strings.Split(draft.Guesses[key], "; ") {
			if part != "" && !strings.Contains(part, "so it opens at localhost:") {
				kept = append(kept, part)
			}
		}
		draft.Guesses[key] = strings.Join(append(kept, note), "; ")
		draft.Notes = slices.DeleteFunc(draft.Notes, func(text string) bool {
			return strings.HasPrefix(text, move.member.Name+": local port")
		})
	}
}

// moveGuess moves a guess about a member's field to a sandbox's field.
func moveGuess(draft *Draft, member, field, sandbox, sandboxField string) {
	key := "services." + member + "." + field
	if reason, ok := draft.Guesses[key]; ok {
		delete(draft.Guesses, key)
		draft.Guesses["services."+sandbox+"."+sandboxField] = reason
	}
}

// dependsOn reports whether a service depends on another.
func dependsOn(service *manifest.Service, name string) bool {
	return slices.Contains(service.DependsOn, name)
}

// sharedEnv returns the environment variables that don't conflict between
// members: ones that every member that sets them sets to the same value.
// Variables that do conflict, such as PORT, are set per process.
func sharedEnv(members []*manifest.Service) map[string]string {
	shared := make(map[string]string)
	conflicts := make(map[string]bool)
	for _, member := range members {
		for key, value := range member.Env {
			if existing, ok := shared[key]; ok && existing != value {
				conflicts[key] = true
			}
			shared[key] = value
		}
	}
	for key := range conflicts {
		delete(shared, key)
	}
	return shared
}

// processEnv returns a member's environment variables that the sandbox
// doesn't set for everyone.
func processEnv(member *manifest.Service, shared map[string]string) map[string]string {
	env := make(map[string]string)
	for key, value := range member.Env {
		if _, ok := shared[key]; !ok {
			env[key] = value
		}
	}
	return env
}

// withEnv prefixes a command with exports of environment variables, so that
// they apply to the whole command (including commands joined with "&&").
func withEnv(env map[string]string, command string) string {
	if len(env) == 0 {
		return command
	}
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	assignments := make([]string, len(keys))
	for i, key := range keys {
		assignments[i] = key + "=" + shellWord(env[key])
	}
	return "export " + strings.Join(assignments, " ") + " && " + command
}

// inFolder runs a command in a project folder, from the project root. A
// command that's joined with others is wrapped in a subshell, so that the
// folder change doesn't affect the commands after it.
func inFolder(folder, command string, alone bool) string {
	if folder == "" || folder == "." {
		return command
	}
	if alone {
		return "cd " + shellWord(folder) + " && " + command
	}
	return "(cd " + shellWord(folder) + " && " + command + ")"
}

// imageVersionPattern matches the leading version number of an image tag,
// such as "22" in "node:22-bookworm" or "3.13" in "python:3.13-bookworm".
var imageVersionPattern = regexp.MustCompile(`^(\d+)(?:\.(\d+))?`)

// newestImage returns the member image with the highest version.
func newestImage(members []*manifest.Service) string {
	best, bestMajor, bestMinor := members[0].Image, -1, -1
	for _, member := range members {
		_, tag, _ := strings.Cut(member.Image, ":")
		match := imageVersionPattern.FindStringSubmatch(tag)
		if match == nil {
			continue
		}
		major, _ := strconv.Atoi(match[1])
		minor, _ := strconv.Atoi(match[2])
		if major > bestMajor || (major == bestMajor && minor > bestMinor) {
			best, bestMajor, bestMinor = member.Image, major, minor
		}
	}
	return best
}

// distinctImages returns the members' images, without repeats, in order.
func distinctImages(members []*manifest.Service) []string {
	var images []string
	for _, member := range members {
		images = appendMissing(images, member.Image)
	}
	return images
}

// hoistTasks runs the tasks that a sandbox's apps' task-runner tasks depend
// on (such as "^build") once, before the apps start, in one run that sees
// every app, so that apps starting together don't build the same libraries
// at the same time. Each app then starts without them.
func hoistTasks(draft *Draft, sandbox *manifest.Service, members []*manifest.Service, apps map[string]*App) {
	if len(sandbox.Processes) < 2 {
		return
	}
	var hoisted []*runnerTask
	var carets, own []string
	for _, member := range members {
		app := apps[member.Name]
		if app == nil || app.task == nil {
			continue
		}
		task := app.task
		if len(hoisted) > 0 && (task.tool != hoisted[0].tool || task.exec != hoisted[0].exec) {
			continue
		}
		if !task.known {
			draft.Guesses["services."+sandbox.Name+".processes."+member.Name] = fmt.Sprintf(
				"runs the tasks that %s depends on itself, since they can't run ahead of it (one is long-running, or isn't described in a way Elsehost reads); if other apps depend on the same ones, they may build them at the same time",
				task.task)
			continue
		}
		if len(task.deps) == 0 {
			continue
		}
		hoisted = append(hoisted, task)
		for _, dep := range task.deps {
			if bare, ok := strings.CutPrefix(dep, "^"); ok {
				carets = appendMissing(carets, bare)
			} else {
				own = appendMissing(own, dep)
			}
		}
	}
	if len(hoisted) == 0 {
		return
	}

	tool, exec := hoisted[0].tool, hoisted[0].exec
	var steps []string
	switch tool {
	case "turbo":
		filters := func(suffix string) string {
			parts := make([]string, len(hoisted))
			for i, task := range hoisted {
				parts[i] = "--filter=" + shellWord(task.project+suffix)
			}
			return strings.Join(parts, " ")
		}
		if len(carets) > 0 {
			steps = append(steps, fmt.Sprintf("%s turbo run %s %s --env-mode=loose", exec, strings.Join(carets, " "), filters("^...")))
		}
		if len(own) > 0 {
			steps = append(steps, fmt.Sprintf("%s turbo run %s %s --env-mode=loose", exec, strings.Join(own, " "), filters("")))
		}
	case "nx":
		projects := make([]string, len(hoisted))
		for i, task := range hoisted {
			projects[i] = task.project
		}
		// Nx can't select only a project's dependencies, so a target that
		// the apps' dependencies need ("^build") runs for the apps too.
		steps = append(steps, fmt.Sprintf("%s nx run-many -t %s -p %s", exec,
			strings.Join(appendMissing(carets, own...), ","), strings.Join(projects, ",")))
	}
	sandbox.Before = append(steps, sandbox.Before...)
	draft.Guesses["services."+sandbox.Name+".before"] = joinReasons(
		"runs the tasks that the apps depend on (from "+map[string]string{"turbo": "turbo.json", "nx": "nx.json and project.json"}[tool]+") once, before they start, so that they don't build the same libraries at the same time; check that these are the right tasks",
		draft.Guesses["services."+sandbox.Name+".before"])

	for i, process := range sandbox.Processes {
		for _, task := range hoisted {
			if apps[process.Name] == nil || apps[process.Name].task != task {
				continue
			}
			switch tool {
			case "turbo":
				marker := " turbo run " + task.task + " "
				sandbox.Processes[i].Command = strings.Replace(process.Command, marker, marker+"--only ", 1)
			case "nx":
				marker := " nx run " + task.project + ":" + task.task
				sandbox.Processes[i].Command = strings.Replace(process.Command, marker, marker+" --excludeTaskDependencies", 1)
			}
		}
	}
}

// joinReasons joins guess reasons, skipping empty ones.
func joinReasons(reasons ...string) string {
	var parts []string
	for _, reason := range reasons {
		if reason != "" {
			parts = append(parts, reason)
		}
	}
	return strings.Join(parts, "; ")
}
