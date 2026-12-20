package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	// DefaultConfigurationFileName is the name given to new project files.
	DefaultConfigurationFileName = "elsehost.yaml"
	// LockFileExtension is the extension added to a configuration file path in
	// order to compute the corresponding lock file.
	LockFileExtension = ".lock"
)

// ConfigurationFileNames are the names a project file may have, in the order
// they're looked for. The offload names come from before the CLI was called
// eh, and are still read.
var ConfigurationFileNames = []string{"elsehost.yaml", "elsehost.yml", "offload.yml", "offload.yaml"}

// legacyNames are the ConfigurationFileNames from before the rename.
var legacyNames = map[string]bool{"offload.yml": true, "offload.yaml": true}

// ConfigurationFileName returns the name of the project file in directory:
// the first of ConfigurationFileNames that exists, or
// DefaultConfigurationFileName when none does. A directory with both an
// elsehost and an offload project file is an error, so that a project never
// runs from the file its developer didn't mean.
func ConfigurationFileName(directory string) (string, error) {
	var current, legacy string
	for _, name := range ConfigurationFileNames {
		info, err := os.Stat(filepath.Join(directory, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return "", fmt.Errorf("unable to check for %s: %w", name, err)
		} else if info.IsDir() {
			continue
		}
		if legacyNames[name] {
			if legacy == "" {
				legacy = name
			}
		} else if current == "" {
			current = name
		}
	}
	switch {
	case current != "" && legacy != "":
		return "", fmt.Errorf("both %s and %s are in this folder: keep one (%s is the current name)", current, legacy, current)
	case current != "":
		return current, nil
	case legacy != "":
		return legacy, nil
	}
	return DefaultConfigurationFileName, nil
}
