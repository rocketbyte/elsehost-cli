// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package share

import (
	"fmt"
	"net"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Spec describes a port to share with a quick link.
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
	return Origin(s.Service, s.Port)
}

// Origin returns the address of a service's port on the project's network.
func Origin(service string, port uint16) string {
	return fmt.Sprintf("http://%s:%d", service, port)
}

// HostHeader returns the Host header an app sees on this computer, which
// connectors send unless the public hostname is kept.
func HostHeader(localPort uint16) string {
	if localPort == 0 {
		return "localhost"
	}
	return fmt.Sprintf("localhost:%d", localPort)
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
	// ProblemTunnelInUse means another connector already runs the tunnel.
	ProblemTunnelInUse = "tunnel-in-use"
	// ProblemOtherTunnel means the project's connector runs another tunnel.
	ProblemOtherTunnel = "other-tunnel"
)

// directoryPattern matches server folders that are safe in a script.
var directoryPattern = regexp.MustCompile(`^(~/)?[A-Za-z0-9._/-]+$`)

// validate checks that a spec is safe to put in a script.
func (s *Spec) validate() error {
	if _, err := s.Name(); err != nil {
		return err
	}
	return validateLocation(s.Directory, s.ComposeFile)
}

// validateLocation checks a project's folder and Compose file.
func validateLocation(directory, composeFile string) error {
	if !directoryPattern.MatchString(directory) || strings.Contains(directory, "..") {
		return fmt.Errorf("unsupported project folder %q", directory)
	}
	if !directoryPattern.MatchString(composeFile) || strings.HasPrefix(composeFile, "/") || strings.Contains(composeFile, "..") {
		return fmt.Errorf("unsupported Compose file %q", composeFile)
	}
	return nil
}

// StartScript returns a script that starts the quick-link connector for a
// spec, unless it already runs. It prints markerExists or markerStarted with
// the connector's id, then markerMetrics with the host address of its
// metrics server; or markerProblem with a problem (still exiting with status
// 0, so that the caller gets the output).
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

	// The connector joins the network of the app's running container, where
	// Compose's DNS resolves the service name.
	line(`app=$(docker compose -f %s ps -q --status running %s 2>/dev/null | head -n 1)`, shellQuote(spec.ComposeFile), shellQuote(spec.Service))
	line(`if [ -z "$app" ]; then echo "%s %s"; exit 0; fi`, markerProblem, ProblemAppStopped)
	line(`network=$(docker inspect -f '{{range $key, $value := .NetworkSettings.Networks}}{{println $key}}{{end}}' "$app" | grep -v -x -e host -e none -e '' | head -n 1)`)
	line(`if [ -z "$network" ]; then echo "%s %s"; exit 0; fi`, markerProblem, ProblemNoNetwork)

	// The connector never runs as root.
	line(`uid=$(id -u); gid=$(id -g)`)
	line(`if [ "$uid" = 0 ]; then uid=65532; gid=65532; fi`)
	if !spec.KeepHost {
		proxyLines(line, spec.Project, spec.target())
	}

	labels := []string{
		LabelShare + "=1",
		LabelProject + "=" + spec.Project,
		LabelService + "=" + spec.Service,
		LabelPort + "=" + strconv.Itoa(int(spec.Port)),
		LabelLocalPort + "=" + strconv.Itoa(int(spec.LocalPort)),
		LabelMode + "=" + string(ModeQuick),
	}
	line("%s", runCommand(labels, "", connectorArguments(spec)))
	line(`echo "%s $id"`, markerStarted)
	line(`echo "%s $(docker port "$name" %d/tcp | head -n 1)"`, markerMetrics, metricsPort)
	return script.String(), nil
}

// runCommand returns the hardened "docker run" of a connector named "$name"
// on "$network", as "$uid:$gid", which sets "id".
func runCommand(labels []string, mount string, arguments []string) string {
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
	for _, argument := range arguments {
		run.WriteString(" " + shellQuote(argument))
	}
	run.WriteString(")")
	return run.String()
}

// baseArguments are cloudflared's arguments for every connector.
func baseArguments() []string {
	return []string{
		"tunnel",
		"--no-autoupdate",
		"--loglevel", "info",
		// QUIC, falling back to HTTP/2 where UDP is blocked.
		"--protocol", "auto",
		"--edge-ip-version", "auto",
		"--metrics", fmt.Sprintf("0.0.0.0:%d", metricsPort),
	}
}

// connectorArguments returns cloudflared's arguments for a quick link: it
// reaches the app through its proxy (see ProxyImage), or directly when the
// public hostname is kept.
func connectorArguments(spec *Spec) []string {
	origin := spec.Origin()
	if !spec.KeepHost {
		origin, _ = ProxyOrigin(spec.Project, spec.Service, spec.Port)
	}
	return append(baseArguments(), "--url", origin)
}

// target returns the app port a spec shares.
func (s *Spec) target() Target {
	return Target{Service: s.Service, Port: s.Port, LocalPort: s.LocalPort}
}

// TunnelSpec describes a project's connector for its custom domain.
type TunnelSpec struct {
	// Project is the Compose project name.
	Project string
	// Directory and ComposeFile locate the project on the server.
	Directory, ComposeFile string
	// Token runs the tunnel.
	Token *Token
	// Managed indicates that Offload manages the tunnel's routes through
	// the Cloudflare API, in Account.
	Managed bool
	Account string
}

// validate checks that a spec is safe to put in a script.
func (s *TunnelSpec) validate() error {
	if _, err := TunnelContainerName(s.Project); err != nil {
		return err
	}
	if err := validateLocation(s.Directory, s.ComposeFile); err != nil {
		return err
	}
	if s.Token == nil || !s.Token.heredocSafe() || !tunnelIDPattern.MatchString(s.Token.TunnelID) {
		return errInvalidToken
	}
	if s.Managed && !accountPattern.MatchString(s.Account) {
		return fmt.Errorf("unsupported Cloudflare account %q", s.Account)
	}
	return nil
}

// accountPattern matches Cloudflare account ids.
var accountPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// StartTunnelScript returns a script that starts a project's connector for
// its custom domain, unless it already runs the tunnel. The connector joins
// every network of the project's running services, so that each service's
// name resolves. Its output is like StartScript's.
//
// The tunnel token travels inside the script (over SSH's standard input), is
// written to a file only the server user can read, and is mounted read-only
// into the connector: it never appears in a command line or an environment.
func StartTunnelScript(spec *TunnelSpec) (string, error) {
	if err := spec.validate(); err != nil {
		return "", err
	}
	name, _ := TunnelContainerName(spec.Project)
	var script strings.Builder
	line := func(format string, arguments ...any) {
		fmt.Fprintf(&script, format+"\n", arguments...)
	}
	line("set -eu")
	line("cd %s", serverPath(spec.Directory))
	line("name=%s", name)
	line("tunnel=%s", spec.Token.TunnelID)
	line(`networks=$(for container in $(docker compose -f %s ps -q --status running 2>/dev/null); do`, shellQuote(spec.ComposeFile))
	line(`  docker inspect -f '{{range $key, $value := .NetworkSettings.Networks}}{{println $key}}{{end}}' "$container"`)
	line(`done | grep -v -x -e host -e none -e '' | sort -u)`)
	line(`if [ -z "$networks" ]; then echo "%s %s"; exit 0; fi`, markerProblem, ProblemNoNetwork)

	// A connector that runs the tunnel is reused, and joins networks that
	// were added since it started.
	line(`state=$(docker inspect -f '{{.State.Status}}' "$name" 2>/dev/null || true)`)
	line(`if [ "$state" = running ] || [ "$state" = restarting ]; then`)
	line(`  current=$(docker inspect -f '{{index .Config.Labels "%s"}}' "$name")`, LabelTunnel)
	line(`  if [ "$current" != "$tunnel" ]; then echo "%s %s $current"; exit 0; fi`, markerProblem, ProblemOtherTunnel)
	line(`  for network in $networks; do docker network connect "$network" "$name" >/dev/null 2>&1 || true; done`)
	line(`  echo "%s $(docker inspect -f '{{.Id}}' "$name")"`, markerExists)
	line(`  echo "%s $(docker port "$name" %d/tcp | head -n 1)"`, markerMetrics, metricsPort)
	line("  exit 0")
	line("fi")
	line(`if [ -n "$state" ]; then docker rm -f "$name" >/dev/null; fi`)

	// One tunnel runs in one place, so that its hostnames reach one project.
	line(`other=$(docker ps -a --filter label=%s --filter label=%s="$tunnel" --format '{{.Names}}' | grep -v -x "$name" | head -n 1 || true)`, LabelShare, LabelTunnel)
	line(`if [ -n "$other" ]; then echo "%s %s $other"; exit 0; fi`, markerProblem, ProblemTunnelInUse)

	// The connector runs as the server user, so that it can read the token
	// file only that user can read, and never as root.
	line(`uid=$(id -u); gid=$(id -g)`)
	token := writeToken(line, &script, spec.Project, name, spec.Token)
	line(`if [ "$uid" = 0 ]; then uid=65532; gid=65532; chown "$uid:$gid" %s; fi`, token)
	line(`network=$(echo "$networks" | head -n 1)`)

	managed := "0"
	if spec.Managed {
		managed = "1"
	}
	labels := []string{
		LabelShare + "=1",
		LabelProject + "=" + spec.Project,
		LabelMode + "=" + string(ModeDomain),
		LabelTunnel + "=" + spec.Token.TunnelID,
		LabelManaged + "=" + managed,
	}
	if spec.Managed {
		labels = append(labels, LabelAccount+"="+spec.Account)
	}
	mount := fmt.Sprintf(" \\\n  -v %s:%s:ro", token, tokenInContainer)
	line("%s", runCommand(labels, mount, append(baseArguments(), "run", "--token-file", tokenInContainer)))
	line(`for network in $(echo "$networks" | tail -n +2); do docker network connect "$network" "$name" >/dev/null; done`)
	line(`echo "%s $id"`, markerStarted)
	line(`echo "%s $(docker port "$name" %d/tcp | head -n 1)"`, markerMetrics, metricsPort)
	return script.String(), nil
}

// writeToken writes lines that store a tunnel token in a file only the server
// user can read, and returns the file's quoted path.
func writeToken(line func(string, ...any), script *strings.Builder, project, name string, token *Token) string {
	tokens := serverPath("~/" + TokensDir(project))
	file := serverPath("~/" + path.Join(TokensDir(project), name+".token"))
	line("umask 077")
	line(`mkdir -p %s`, tokens)
	line(`chmod 700 %s %s %s`, serverPath("~/"+credentialsDir), serverPath("~/"+path.Join(credentialsDir, project)), tokens)
	line(`cat >%s.tmp <<'OFFLOAD_TOKEN_END'`, file)
	script.WriteString(token.value + "\n")
	line("OFFLOAD_TOKEN_END")
	line(`mv %[1]s.tmp %[1]s`, file)
	return file
}

// HostIdentityScript prints who and where the host is ("user@hostname"),
// which names the project's tunnel on that host.
const HostIdentityScript = `printf '%s@%s\n' "$(id -un)" "$(hostname)"` + "\n"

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
		if !isProjectConnector(project, name) {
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
