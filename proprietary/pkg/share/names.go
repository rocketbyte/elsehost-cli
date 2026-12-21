// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// Image is the cloudflared image that connectors run, pinned by digest so
// that it only changes with a reviewed Offload release. The index covers
// linux/amd64 and linux/arm64.
const Image = "cloudflare/cloudflared:2026.12.2@sha256:1984c699f48667554b8249e4f4953bf3d217ec20a9f6974a3770fb79712087e4"

// Labels of connector containers. They deliberately don't include Compose's
// project label, which would make Compose remove connectors as orphans.
const (
	// LabelShare marks a connector.
	LabelShare = "dev.offload.share"
	// LabelProject is the Compose project name of the shared app.
	LabelProject = "dev.offload.project"
	// LabelService is the Compose service of the shared app.
	LabelService = "dev.offload.service"
	// LabelPort is the shared container port.
	LabelPort = "dev.offload.port"
	// LabelLocalPort is the port the project forwards to this computer.
	LabelLocalPort = "dev.offload.local-port"
	// LabelMode is the share's mode.
	LabelMode = "dev.offload.mode"
	// LabelTunnel is the Cloudflare tunnel id of a project connector.
	LabelTunnel = "dev.offload.tunnel"
	// LabelAccount is the Cloudflare account of a project connector's
	// tunnel, when Offload manages it.
	LabelAccount = "dev.offload.account"
	// LabelManaged is "1" on a project connector whose tunnel Offload
	// manages through the Cloudflare API, and "0" when the developer manages
	// its routes in the dashboard.
	LabelManaged = "dev.offload.managed"
)

// metricsPort is the port of the connector's metrics server inside its
// container. It's published on the host's loopback interface only.
const metricsPort = 20241

// credentialsDir is the server folder, in the home folder, that keeps each
// project's secrets (see stack.RegistryCredentialsDir).
const credentialsDir = ".offload-credentials"

// TokensDir returns the server folder, relative to the home folder, that
// keeps a project's tunnel tokens while its shares run.
func TokensDir(project string) string {
	return path.Join(credentialsDir, project, "shares")
}

// Mode is how a port is shared.
type Mode string

const (
	// ModeQuick is a Quick Tunnel: a random trycloudflare.com hostname,
	// with no account.
	ModeQuick Mode = "quick"
	// ModeDomain shares on a custom domain through the project's tunnel:
	// one remotely-managed tunnel, and one connector, per project on its
	// host, with one public hostname per shared port.
	ModeDomain Mode = "domain"
)

// namePattern matches the parts of a connector name: Compose project and
// service names, which manifests and Compose already restrict.
var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)

// ContainerName returns the name of the connector that shares a service's
// container port.
func ContainerName(project, service string, port uint16) (string, error) {
	if !namePattern.MatchString(project) {
		return "", fmt.Errorf("unsupported project name %q", project)
	}
	if !namePattern.MatchString(service) {
		return "", fmt.Errorf("unsupported service name %q", service)
	}
	if port == 0 {
		return "", fmt.Errorf("no port to share for %q", service)
	}
	return fmt.Sprintf("offload-share-%s-%s-%d", project, service, port), nil
}

// TunnelContainerName returns the name of a project's connector for its
// custom domain.
func TunnelContainerName(project string) (string, error) {
	if !namePattern.MatchString(project) {
		return "", fmt.Errorf("unsupported project name %q", project)
	}
	return "offload-tunnel-" + project, nil
}

// isProjectConnector tells whether a name is one of a project's connectors.
func isProjectConnector(project, name string) bool {
	tunnel, _ := TunnelContainerName(project)
	return (strings.HasPrefix(name, "offload-share-"+project+"-") || name == tunnel) && namePattern.MatchString(name)
}

// CleanupCommand returns a command line that removes a project's connectors
// and tunnel tokens from its server, and succeeds when there are none. It
// avoids "$" and single quotes, so that it can be embedded in a double-quoted
// argument on any shell, including Windows' cmd.exe.
func CleanupCommand(project string) (string, error) {
	if !namePattern.MatchString(project) {
		return "", fmt.Errorf("unsupported project name %q", project)
	}
	filter := projectFilter(project)
	return strings.Join([]string{
		"docker ps -aq " + filter + " | xargs docker rm -f >/dev/null 2>&1",
		"rm -rf ~/" + TokensDir(project),
		"true",
	}, "; "), nil
}

// projectFilter returns docker filter flags that select a project's
// connectors. Docker combines label filters with "and".
func projectFilter(project string) string {
	return fmt.Sprintf("--filter label=%s --filter label=%s=%s", LabelShare, LabelProject, project)
}
