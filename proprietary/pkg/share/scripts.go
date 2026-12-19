// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"errors"
	"fmt"
	"net"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Spec describes a port to share.
type Spec struct {
	// Project is the Compose project name.
	Project string
	// Directory is the project's folder on the server, such as
	// "~/offload/shop".
	Directory string
	// ComposeFile is the Compose file, relative to Directory.
	ComposeFile string
	// Service is the Compose service that listens on Port.
	Service string
	// Port is the container port to share.
	Port uint16
	// LocalPort is the port the project forwards to this computer, which
	// is the Host header the app normally sees. Zero if it has none.
	LocalPort uint16
	// Mode is how the port is shared.
	Mode Mode
	// Token is the tunnel's token, for ModeDomain.
	Token *Token
	// KeepHost passes the public hostname to the app as the Host header
	// instead of the one it sees on this computer.
	KeepHost bool
}

// Name returns the share's connector name.
func (s *Spec) Name() (string, error) {
	return ContainerName(s.Project, s.Service, s.Port)
}

// Origin returns the address the connector sends requests to: the service
// on the project's network.
func (s *Spec) Origin() string {
	return fmt.Sprintf("http://%s:%d", s.Service, s.Port)
}

// tokenInContainer is where a connector reads its tunnel token.
const tokenInContainer = "/run/offload/token"

// Script output markers. Lines that start with "@@" are for the runtime;
// anything else is diagnostic output.
const (
	markerExists  = "@@exists"
	markerStarted = "@@started"
	markerMetrics = "@@metrics"
	markerProblem = "@@problem"
)

// Problems reported by scripts, which the caller turns into messages.
const (
	// ProblemAppStopped means the shared service has no running container.
	ProblemAppStopped = "app-stopped"
	// ProblemNoNetwork means the service's container has no network that
	// the connector could join, such as with "network_mode: host".
	ProblemNoNetwork = "no-network"
	// ProblemTunnelInUse means another share already runs the tunnel.
	ProblemTunnelInUse = "tunnel-in-use"
)

// directoryPattern matches server folders that are safe in a script.
var directoryPattern = regexp.MustCompile(`^(~/)?[A-Za-z0-9._/-]+$`)

// validate checks that a spec is safe to put in a script.
func (s *Spec) validate() error {
	if _, err := s.Name(); err != nil {
		return err
	}
	if !directoryPattern.MatchString(s.Directory) || strings.Contains(s.Directory, "..") {
		return fmt.Errorf("unsupported project folder %q", s.Directory)
	}
	if !directoryPattern.MatchString(s.ComposeFile) || strings.HasPrefix(s.ComposeFile, "/") || strings.Contains(s.ComposeFile, "..") {
		return fmt.Errorf("unsupported Compose file %q", s.ComposeFile)
	}
	switch s.Mode {
	case ModeQuick:
		if s.Token != nil {
			return errors.New("a quick link doesn't use a tunnel token")
		}
	case ModeDomain:
		if s.Token == nil {
			return errors.New("sharing on your domain needs a tunnel token")
		}
		if !s.Token.heredocSafe() || !tunnelIDPattern.MatchString(s.Token.TunnelID) {
			return errInvalidToken
		}
	default:
		return fmt.Errorf("unknown share mode %q", s.Mode)
	}
	return nil
}

// StartScript returns a script that starts the connector for a spec, unless
// it already runs. It prints markerExists or markerStarted with the
// connector's id, then markerMetrics with the host address of its metrics
// server; or markerProblem with a problem (still exiting with status 0, so
// that the caller gets the output). A tunnel
// token travels inside the script (over SSH's standard input), is written
// to a file only the server user can read, and is mounted read-only into
// the connector: it never appears in a command line or an environment.
func StartScript(spec *Spec) (string, error) {
	if err := spec.validate(); err != nil {
		return "", err
	}
	name, _ := spec.Name()
	var script strings.Builder
	line := func(format string, arguments ...any) {
		fmt.Fprintf(&script, format+"\n", arguments...)
	}
	line("set -eu")
	line("cd %s", serverPath(spec.Directory))
	line("name=%s", name)

	// A connector that runs is reused; one that stopped (such as after a
	// failed start) is replaced.
	line(`state=$(docker inspect -f '{{.State.Status}}' "$name" 2>/dev/null || true)`)
	line(`if [ "$state" = running ] || [ "$state" = restarting ]; then`)
	line(`  echo "%s $(docker inspect -f '{{.Id}}' "$name")"`, markerExists)
	line(`  echo "%s $(docker port "$name" %d/tcp | head -n 1)"`, markerMetrics, metricsPort)
	line("  exit 0")
	line("fi")
	line(`if [ -n "$state" ]; then docker rm -f "$name" >/dev/null; fi`)

	// One tunnel runs in one connector, so that its hostnames point at one
	// app.
	if spec.Mode == ModeDomain {
		line(`other=$(docker ps -a --filter label=%s --filter label=%s=%s --format '{{.Names}}' | head -n 1)`, LabelShare, LabelTunnel, spec.Token.TunnelID)
		line(`if [ -n "$other" ]; then echo "%s %s $other"; exit 0; fi`, markerProblem, ProblemTunnelInUse)
	}

	// The connector joins the network of the app's running container, where
	// Compose's DNS resolves the service name.
	line(`app=$(docker compose -f %s ps -q --status running %s 2>/dev/null | head -n 1)`, shellQuote(spec.ComposeFile), shellQuote(spec.Service))
	line(`if [ -z "$app" ]; then echo "%s %s"; exit 0; fi`, markerProblem, ProblemAppStopped)
	line(`network=$(docker inspect -f '{{range $key, $value := .NetworkSettings.Networks}}{{println $key}}{{end}}' "$app" | grep -v -x -e host -e none -e '' | head -n 1)`)
	line(`if [ -z "$network" ]; then echo "%s %s"; exit 0; fi`, markerProblem, ProblemNoNetwork)

	// The connector runs as the server user, so that it can read the token
	// file only that user can read, and never as root.
	line(`uid=$(id -u); gid=$(id -g)`)
	mount := ""
	if spec.Mode == ModeDomain {
		tokens := serverPath("~/" + TokensDir(spec.Project))
		token := serverPath("~/" + path.Join(TokensDir(spec.Project), name+".token"))
		line("umask 077")
		line(`mkdir -p %s`, tokens)
		line(`chmod 700 %s %s %s`, serverPath("~/"+credentialsDir), serverPath("~/"+path.Join(credentialsDir, spec.Project)), tokens)
		line(`cat >%s.tmp <<'OFFLOAD_TOKEN_END'`, token)
		script.WriteString(spec.Token.value + "\n")
		line("OFFLOAD_TOKEN_END")
		line(`mv %[1]s.tmp %[1]s`, token)
		line(`if [ "$uid" = 0 ]; then uid=65532; gid=65532; chown "$uid:$gid" %s; fi`, token)
		mount = fmt.Sprintf(" \\\n  -v %s:%s:ro", token, tokenInContainer)
	} else {
		line(`if [ "$uid" = 0 ]; then uid=65532; gid=65532; fi`)
	}

	labels := []string{
		LabelShare + "=1",
		LabelProject + "=" + spec.Project,
		LabelService + "=" + spec.Service,
		LabelPort + "=" + strconv.Itoa(int(spec.Port)),
		LabelLocalPort + "=" + strconv.Itoa(int(spec.LocalPort)),
		LabelMode + "=" + string(spec.Mode),
	}
	if spec.Mode == ModeDomain {
		labels = append(labels, LabelTunnel+"="+spec.Token.TunnelID)
	}
	var run strings.Builder
	run.WriteString(`id=$(docker run -d --name "$name"`)
	for _, label := range labels {
		run.WriteString(" --label " + shellQuote(label))
	}
	run.WriteString(` \` + "\n" + `  --network "$network" --user "$uid:$gid"`)
	run.WriteString(` \` + "\n" + `  --read-only --tmpfs /tmp:rw,noexec,nosuid,size=8m --cap-drop ALL --security-opt no-new-privileges:true`)
	run.WriteString(` \` + "\n" + `  --memory 128m --cpus 0.5 --pids-limit 128 --restart unless-stopped`)
	run.WriteString(` \` + "\n" + `  --log-driver json-file --log-opt max-size=1m --log-opt max-file=2`)
	fmt.Fprintf(&run, ` \`+"\n"+`  -p 127.0.0.1::%d`, metricsPort)
	run.WriteString(mount)
	run.WriteString(` \` + "\n  " + Image)
	for _, argument := range connectorArguments(spec) {
		run.WriteString(" " + shellQuote(argument))
	}
	run.WriteString(")")
	line("%s", run.String())
	line(`echo "%s $id"`, markerStarted)
	line(`echo "%s $(docker port "$name" %d/tcp | head -n 1)"`, markerMetrics, metricsPort)
	return script.String(), nil
}

// connectorArguments returns cloudflared's arguments for a spec.
func connectorArguments(spec *Spec) []string {
	arguments := []string{
		"tunnel",
		"--no-autoupdate",
		"--loglevel", "info",
		// QUIC, falling back to HTTP/2 where UDP is blocked.
		"--protocol", "auto",
		"--edge-ip-version", "auto",
		"--metrics", fmt.Sprintf("0.0.0.0:%d", metricsPort),
	}
	if spec.Mode == ModeDomain {
		// The tunnel's routes, set in the dashboard, name the origin.
		return append(arguments, "run", "--token-file", tokenInContainer)
	}
	arguments = append(arguments, "--url", spec.Origin())
	// Dev servers (Vite, webpack, Django, Rails) refuse Host headers they
	// don't know, so the app sees the Host it sees on this computer.
	if !spec.KeepHost {
		host := "localhost"
		if spec.LocalPort != 0 {
			host = fmt.Sprintf("localhost:%d", spec.LocalPort)
		}
		arguments = append(arguments, "--http-host-header", host)
	}
	return arguments
}

// Started is what StartScript reported.
type Started struct {
	// ID is the connector's container id.
	ID string
	// Existing indicates that the connector already ran.
	Existing bool
	// MetricsAddress is the host address of the connector's metrics
	// server, such as "127.0.0.1:55012".
	MetricsAddress string
	// Problem is a problem that kept the connector from starting, and
	// Detail its details.
	Problem, Detail string
}

// ParseStarted reads StartScript's output.
func ParseStarted(output string) *Started {
	started := &Started{}
	for _, line := range strings.Split(output, "\n") {
		marker, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch marker {
		case markerExists, markerStarted:
			started.ID, started.Existing = strings.TrimSpace(rest), marker == markerExists
		case markerMetrics:
			started.MetricsAddress = metricsAddress(rest)
		case markerProblem:
			started.Problem, started.Detail, _ = strings.Cut(strings.TrimSpace(rest), " ")
		}
	}
	return started
}

// metricsAddress normalizes "docker port" output ("127.0.0.1:55012" or
// "[::1]:55012") to an address, or returns "" if it isn't on loopback.
func metricsAddress(text string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(text))
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return ""
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return ""
	}
	return net.JoinHostPort(host, port)
}

// StopScript returns a script that removes connectors of a project and
// their tokens. It succeeds when they're already gone.
func StopScript(project string, names []string) (string, error) {
	if !namePattern.MatchString(project) {
		return "", fmt.Errorf("unsupported project name %q", project)
	}
	var script strings.Builder
	script.WriteString("set -u\nfailed=0\n")
	for _, name := range names {
		if !strings.HasPrefix(name, "offload-share-"+project+"-") || !namePattern.MatchString(name) {
			return "", fmt.Errorf("%q isn't a share of %q", name, project)
		}
		fmt.Fprintf(&script, "if docker inspect %[1]s >/dev/null 2>&1; then docker rm -f %[1]s >/dev/null || failed=1; fi\n", name)
		fmt.Fprintf(&script, "rm -f %s\n", serverPath("~/"+path.Join(TokensDir(project), name+".token")))
	}
	script.WriteString("exit $failed\n")
	return script.String(), nil
}

// LogsScript returns a script that prints the last lines of a connector's
// log, which explain why it couldn't connect.
func LogsScript(name string) string {
	return fmt.Sprintf("docker logs --tail 40 %s 2>&1 || true\n", shellQuote(name))
}

// serverPath quotes a server path for a shell, keeping a leading "~/" (the
// server's home folder) working.
func serverPath(value string) string {
	if rest, ok := strings.CutPrefix(value, "~/"); ok {
		return `"$HOME"/` + shellQuote(rest)
	}
	return shellQuote(value)
}

// shellQuote quotes a value as a single POSIX shell word.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
