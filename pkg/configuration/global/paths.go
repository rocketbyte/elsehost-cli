package global

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rocketbyte/offload-runtime/pkg/filesystem"
)

// ConfigurationPath returns the path of the YAML-based global configuration
// file: ~/.elsehost.yml, or ~/.offload.yml when only that one exists (its
// name from before the CLI was called eh). It does not verify that the file
// exists.
func ConfigurationPath() (string, error) {
	// Compute the path to the user's home directory.
	homeDirectoryPath, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("unable to compute path to home directory: %w", err)
	}
	return configurationPathIn(homeDirectoryPath), nil
}

// configurationPathIn returns the global configuration path in a home
// directory.
func configurationPathIn(home string) string {
	current := filepath.Join(home, filesystem.MutagenGlobalConfigurationName)
	if _, err := os.Stat(current); errors.Is(err, os.ErrNotExist) {
		legacy := filepath.Join(home, filesystem.MutagenLegacyGlobalConfigurationName)
		if _, err := os.Stat(legacy); err == nil {
			return legacy
		}
	}
	return current
}
