// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/fatih/color"
	"go.yaml.in/yaml/v4"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/autoconfig"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/compose"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/detect"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/doctor"
)

// Strategies describe how a project runs.
const (
	// strategyCompose runs the project's own Compose file.
	strategyCompose = "compose"
	// strategyDetect runs a Compose file generated from detection.
	strategyDetect = "detect"
	// strategyExisting runs a hand-maintained offload.yml.
	strategyExisting = "existing"
)

// setup describes how a project runs and, for detected projects, what was
// detected and generated.
type setup struct {
	// strategy is strategyCompose or strategyDetect.
	strategy string
	// composeFile is the Compose file path relative to the project.
	composeFile string
	// project is the parsed Compose project.
	project *compose.Project
	// configFound indicates that offload.config.yml exists.
	configFound bool
	// config is the loaded configuration (empty if there's no file).
	config *detect.Config
	// ignores are the extra sync ignores.
	ignores []string
	// report is the detection report (detected projects only).
	report *detect.Report
	// generated holds the generated files (detected projects only).
	generated *detect.Generated
}

// resolveSetup works out how to run the project in directory. composeFlag is
// the Compose file the user asked for, if any, and projectName is the
// Compose project name.
//
// portInUse, if set, reports ports that are taken, so that detected apps are
// published at free ports.
func resolveSetup(directory, composeFlag, projectName string, portInUse func(int) bool) (*setup, error) {
	config, found, err := detect.LoadConfig(directory)
	if err != nil {
		return nil, err
	}
	result := &setup{configFound: found, config: config, ignores: config.Ignore}

	composeFile := composeFlag
	if composeFile == "" {
		if composeFile, err = compose.Find(directory); errors.Is(err, compose.ErrNotFound) {
			composeFile = ""
		} else if err != nil {
			return nil, err
		}
	}
	useCompose := composeFlag != ""
	if !useCompose {
		if useCompose, err = config.UseCompose(composeFile); err != nil {
			return nil, err
		}
	}
	if useCompose {
		result.strategy, result.composeFile = strategyCompose, filepath.ToSlash(composeFile)
		if result.project, err = compose.Load(filepath.Join(directory, composeFile)); err != nil {
			return nil, err
		}
		// Ejected Compose files keep the containers' home folder in the
		// project, so it must not sync either.
		result.ignores = append(append([]string(nil), result.ignores...), "/"+detect.GeneratedHome)
		return result, nil
	}

	// Detect the project and generate a Compose file for it.
	result.strategy, result.composeFile = strategyDetect, detect.GeneratedComposeFile
	if result.report, err = detect.Run(directory); err != nil {
		return nil, err
	}
	if err := result.report.Apply(config); err != nil {
		return nil, err
	}
	if len(result.report.Apps) == 0 {
		return result, errors.New("couldn't work out how to run this project; see \"offload detect\", " +
			"then describe the apps in " + detect.ConfigFileName + " (\"offload init\" creates one) or add a compose.yaml")
	}
	if result.generated, err = detect.Generate(result.report, detect.GenerateOptions{ProjectName: projectName, PortInUse: portInUse}); err != nil {
		return nil, err
	}
	if result.project, err = compose.Parse(result.generated.Compose, func(string) (string, bool) { return "", false }); err != nil {
		return nil, fmt.Errorf("generated Compose file is invalid: %w", err)
	}
	result.ignores = result.generated.Ignores
	return result, nil
}

// projectNameFor returns the Compose project name for a directory, honoring
// an explicit name.
func projectNameFor(directory, name string) string {
	if name != "" {
		return name
	}
	return autoconfig.SanitizeProjectName(filepath.Base(directory))
}

// generatedProjectName reads the project name from an existing generated
// Compose file, or returns "" if there isn't one.
func generatedProjectName(directory string) string {
	data, err := os.ReadFile(filepath.Join(directory, filepath.FromSlash(detect.GeneratedComposeFile)))
	if err != nil || !detect.IsGenerated(data) {
		return ""
	}
	var file struct {
		Name string `yaml:"name"`
	}
	if yaml.Unmarshal(data, &file) != nil {
		return ""
	}
	return file.Name
}

// writeGenerated writes the generated Compose file and entrypoint. A
// generated Compose file that the user has edited (removing its marker) is
// kept, and reported as a warning.
func writeGenerated(directory string, generated *detect.Generated) (string, error) {
	dir := filepath.Join(directory, detect.GeneratedDir)
	if err := os.MkdirAll(filepath.Join(dir, "home"), 0o755); err != nil {
		return "", fmt.Errorf("unable to create %s: %w", detect.GeneratedDir, err)
	}
	if err := writeFileAtomic(filepath.Join(dir, ".gitignore"), []byte(detect.GeneratedGitignore), 0o644); err != nil {
		return "", err
	}
	composePath := filepath.Join(directory, filepath.FromSlash(detect.GeneratedComposeFile))
	warning := ""
	if existing, err := os.ReadFile(composePath); err == nil && !detect.IsGenerated(existing) {
		warning = fmt.Sprintf("%s was edited by hand, so it wasn't updated. Delete it to have it generated again, "+
			"or run \"offload eject\" to keep a Compose file of your own.", detect.GeneratedComposeFile)
	} else if err := writeFileAtomic(composePath, generated.Compose, 0o644); err != nil {
		return "", err
	}
	entrypoint := filepath.Join(directory, filepath.FromSlash(detect.GeneratedEntrypoint))
	if err := writeFileAtomic(entrypoint, generated.Entrypoint, 0o755); err != nil {
		return "", err
	}
	return warning, nil
}

// writeFileAtomic writes a file through a temporary file and a rename, so
// that readers (including the sync engine) never see partial content.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("unable to write %s: %w", filepath.Base(path), err)
	}
	defer os.Remove(temporary.Name())
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return fmt.Errorf("unable to write %s: %w", filepath.Base(path), err)
	}
	if err := temporary.Chmod(mode); err != nil {
		temporary.Close()
		return fmt.Errorf("unable to write %s: %w", filepath.Base(path), err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("unable to write %s: %w", filepath.Base(path), err)
	}
	if err := os.Rename(temporary.Name(), path); err != nil {
		return fmt.Errorf("unable to write %s: %w", filepath.Base(path), err)
	}
	return nil
}

// stepMark returns the mark for a detection step.
func stepMark(level detect.StepLevel) string {
	switch level {
	case detect.StepFound:
		return okMark
	case detect.StepWarn:
		return warningMark
	case detect.StepSkip:
		return color.HiBlackString("–")
	default:
		return color.HiBlackString("·")
	}
}

// printDetection writes the detection steps and the resulting apps.
func printDetection(out io.Writer, s *setup) {
	if s.report == nil {
		return
	}
	fmt.Fprintln(out, "Detecting how to run this project...")
	for _, step := range s.report.Steps {
		fmt.Fprintf(out, "  %s %s\n", stepMark(step.Level), step.Message)
	}
	if s.generated != nil {
		for _, note := range s.generated.Notes {
			fmt.Fprintf(out, "  %s %s\n", warningMark, note)
		}
	}
	if !s.configFound {
		fmt.Fprintf(out, "  %s To customize any of this, run \"offload init\" and edit %s.\n",
			color.HiBlackString("·"), detect.ConfigFileName)
	}
	fmt.Fprintln(out)
}

// jsonDetection describes detection in JSON output.
type jsonDetection struct {
	ComposeFile string            `json:"composeFile,omitempty"`
	ConfigFile  string            `json:"configFile,omitempty"`
	Config      *detect.Config    `json:"config,omitempty"`
	Workspace   *detect.Workspace `json:"workspace,omitempty"`
	Apps        []detect.App      `json:"apps"`
	Services    []detect.Service  `json:"services"`
	Steps       []detect.Step     `json:"steps"`
	Notes       []string          `json:"notes"`
	Ports       map[string]int    `json:"ports"`
}

// toJSONDetection converts a setup's detection results.
func toJSONDetection(directory string, s *setup) *jsonDetection {
	if s == nil || s.report == nil {
		return nil
	}
	output := &jsonDetection{
		ComposeFile: s.report.ComposeFile,
		Workspace:   s.report.Workspace,
		Apps:        s.report.Apps,
		Services:    s.report.Services,
		Steps:       s.report.Steps,
		Notes:       []string{},
		Ports:       map[string]int{},
	}
	if s.configFound {
		output.ConfigFile = filepath.Join(directory, detect.ConfigFileName)
		output.Config = s.config
	}
	if s.generated != nil {
		output.Notes = append(output.Notes, s.generated.Notes...)
		output.Ports = s.generated.Ports
	}
	return output
}

// describeApps summarizes detected apps in one line.
func describeApps(report *detect.Report) string {
	var names []string
	for _, app := range report.Apps {
		names = append(names, app.Name)
	}
	description := fmt.Sprintf("%d app(s): %s", len(names), strings.Join(names, ", "))
	if len(report.Services) > 0 {
		var services []string
		for _, service := range report.Services {
			services = append(services, service.Name)
		}
		description += fmt.Sprintf("; services: %s", strings.Join(services, ", "))
	}
	return description
}

// portProbe returns a function that reports ports taken on this computer or
// on the server. If the server can't be reached, only local ports are
// checked; the server checks report the connection problem.
// The server is only contacted the first time a port is checked, so projects
// that run from their own Compose file don't pay for it.
//
// With localOnly, the server isn't contacted at all.
func portProbe(server string, localOnly bool) func(int) bool {
	var once sync.Once
	var serverPorts map[uint16]bool
	return func(port int) bool {
		if port < 1 || port > 65535 {
			return true
		}
		if !localOnly {
			once.Do(func() {
				serverPorts, _ = doctor.ServerPorts(context.Background(), server)
			})
		}
		return serverPorts[uint16(port)] || !doctor.LocalPortFree(uint16(port))
	}
}
