// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package stack

import (
	"bufio"
	"errors"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Private package registries: a project's .npmrc names its registries,
// while the login for them is usually in the developer's own ~/.npmrc,
// which isn't part of the project and so never reaches the server. Offload
// passes just the login lines for the registries that the project names,
// into a file on the server that only the developer can read, outside the
// project folder (so it isn't synced, committed, or seen by Claude Code),
// and installs read it only while they run.

const (
	// RegistryConfigInContainer is where installs find the logins.
	RegistryConfigInContainer = "/run/offload/npmrc"
	// registryConfigVariable tells the entrypoint where the logins are.
	registryConfigVariable = "OFFLOAD_REGISTRY_CONFIG"
	// registryCredentialsDir is the server folder, in the home folder, that
	// keeps each project's logins.
	registryCredentialsDir = ".offload-credentials"
)

// RegistryConfigOnServer returns the path of a project's logins on the
// server, relative to the home folder.
func RegistryConfigOnServer(projectName string) string {
	return path.Join(registryCredentialsDir, projectName, "npmrc")
}

// RegistryCredentialsDir returns a project's folder of logins on the
// server, relative to the home folder.
func RegistryCredentialsDir(projectName string) string {
	return path.Join(registryCredentialsDir, projectName)
}

// RegistryLogins are the logins a project's installs need.
type RegistryLogins struct {
	// Content is the .npmrc lines to pass. It's secret: never print it.
	Content string
	// Hosts are the registries' hosts, for telling the developer.
	Hosts []string
}

// registryLine matches "registry=URL" and "@scope:registry=URL".
var registryLine = regexp.MustCompile(`^\s*(?:@[^:\s]+:)?registry\s*=\s*(\S+)\s*$`)

// loginLine matches a login for a registry: "//host/path/:key=value".
var loginLine = regexp.MustCompile(`^\s*(//[^:\s]+):(_authToken|_auth|username|_password|email)\s*=\s*(.*?)\s*$`)

// variableReference matches ${NAME} in .npmrc values.
var variableReference = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// UserRegistryConfig returns the developer's npm configuration file.
func UserRegistryConfig() string {
	if configured := os.Getenv("NPM_CONFIG_USERCONFIG"); configured != "" {
		return configured
	}
	if configured := os.Getenv("npm_config_userconfig"); configured != "" {
		return configured
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".npmrc")
}

// FindRegistryLogins returns the logins in userConfig for the registries
// that the project's .npmrc names, or nil when there are none.
func FindRegistryLogins(projectRoot, userConfig string) (*RegistryLogins, error) {
	project, err := os.ReadFile(filepath.Join(projectRoot, ".npmrc"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	// The registries, as npm keys logins: "//host/path/".
	var registries []string
	for _, line := range strings.Split(string(project), "\n") {
		if match := registryLine.FindStringSubmatch(line); match != nil {
			if _, rest, ok := strings.Cut(match[1], "://"); ok {
				registry := "//" + rest
				if !strings.HasSuffix(registry, "/") {
					registry += "/"
				}
				registries = append(registries, registry)
			}
		}
	}
	if len(registries) == 0 || userConfig == "" {
		return nil, nil
	}
	file, err := os.Open(userConfig)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	defer file.Close()

	logins := &RegistryLogins{}
	var content strings.Builder
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		match := loginLine.FindStringSubmatch(scanner.Text())
		if match == nil {
			continue
		}
		key := match[1]
		if !strings.HasSuffix(key, "/") {
			key += "/"
		}
		if !slices.ContainsFunc(registries, func(registry string) bool { return strings.HasPrefix(registry, key) }) {
			continue
		}
		// Variables are resolved here, where they're set.
		value := variableReference.ReplaceAllStringFunc(match[3], func(reference string) string {
			return os.Getenv(variableReference.FindStringSubmatch(reference)[1])
		})
		if strings.ContainsAny(value, "\r\n") {
			continue
		}
		content.WriteString(match[1] + ":" + match[2] + "=" + value + "\n")
		host, _, _ := strings.Cut(strings.TrimPrefix(match[1], "//"), "/")
		if !slices.Contains(logins.Hosts, host) {
			logins.Hosts = append(logins.Hosts, host)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if content.Len() == 0 {
		return nil, nil
	}
	logins.Content = content.String()
	return logins, nil
}
