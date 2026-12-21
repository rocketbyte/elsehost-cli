// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package compose

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"go.yaml.in/yaml/v4"
)

// DefaultFileNames are the Compose file names that Docker Compose looks for,
// in order of precedence.
var DefaultFileNames = []string{
	"compose.yaml",
	"compose.yml",
	"docker-compose.yaml",
	"docker-compose.yml",
}

// ErrNotFound indicates that a directory doesn't contain a Compose file.
var ErrNotFound = errors.New("no Compose file found")

// Find returns the name of the Compose file in directory that Docker Compose
// would use by default, or ErrNotFound if there isn't one.
func Find(directory string) (string, error) {
	for _, name := range DefaultFileNames {
		info, err := os.Stat(filepath.Join(directory, name))
		if err == nil && info.Mode().IsRegular() {
			return name, nil
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("unable to check for %s: %w", name, err)
		}
	}
	return "", ErrNotFound
}

// Service is the part of a Compose service that Offload uses.
type Service struct {
	// Name is the service name.
	Name string
	// Ports are the service's port mappings.
	Ports []PortMapping
	// Mounts are the service's bind and volume mounts.
	Mounts []Mount
}

// Project is the part of a Compose project that Offload uses.
type Project struct {
	// Services are the project's services, sorted by name.
	Services []Service
}

// composeFile is the raw structure of a Compose file. Entries are decoded
// loosely because both the short and long syntaxes are allowed.
type composeFile struct {
	Services map[string]struct {
		Ports   []any `yaml:"ports"`
		Volumes []any `yaml:"volumes"`
	} `yaml:"services"`
}

// Load reads the Compose file at path. Variables are interpolated using the
// process environment and the .env file next to the Compose file, matching
// Docker Compose's default behavior.
func Load(path string) (*Project, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("unable to read Compose file: %w", err)
	}
	dotEnv, err := loadDotEnv(filepath.Join(filepath.Dir(path), ".env"))
	if err != nil {
		return nil, err
	}
	return Parse(data, environmentLookup(dotEnv))
}

// Parse decodes Compose file content, resolving variables with lookup.
func Parse(data []byte, lookup LookupFunc) (*Project, error) {
	var raw composeFile
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("unable to parse Compose file: %w", err)
	}

	project := &Project{}
	for name, rawService := range raw.Services {
		service := Service{Name: name}
		for _, entry := range rawService.Ports {
			mappings, err := parsePortEntry(entry, lookup)
			if err != nil {
				return nil, fmt.Errorf("service %q: %w", name, err)
			}
			service.Ports = append(service.Ports, mappings...)
		}
		for _, entry := range rawService.Volumes {
			mount, relevant, err := parseVolumeEntry(entry, lookup)
			if err != nil {
				return nil, fmt.Errorf("service %q: %w", name, err)
			} else if relevant {
				service.Mounts = append(service.Mounts, mount)
			}
		}
		project.Services = append(project.Services, service)
	}

	// Sort services so that results are deterministic.
	sort.Slice(project.Services, func(i, j int) bool {
		return project.Services[i].Name < project.Services[j].Name
	})

	return project, nil
}
