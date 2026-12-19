// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

// Package hostinfo collects a server's hardware specs, live resource usage,
// and Docker containers in a single SSH round trip. It backs the desktop app's
// host views and status bar, so it's designed to be cheap enough to poll.
package hostinfo

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/remote"
)

// Info describes a server at one point in time. Fields that couldn't be
// determined are left at their zero values.
type Info struct {
	// Server is the SSH destination that was inspected.
	Server string `json:"server"`
	// CollectedAt is when the information was collected.
	CollectedAt time.Time `json:"collectedAt"`
	// ConnectMS is the time until the server first responded, which reflects
	// connection health (SSH handshake plus any proxy such as Cloudflare).
	ConnectMS int64 `json:"connectMs"`
	// TotalMS is the time the whole inspection took.
	TotalMS int64 `json:"totalMs"`

	// Hostname is the server's host name.
	Hostname string `json:"hostname"`
	// OS is the operating system name, such as "Ubuntu 24.04.3 LTS".
	OS string `json:"os"`
	// Kernel is the kernel release.
	Kernel string `json:"kernel"`
	// Arch is the machine architecture reported by uname -m.
	Arch string `json:"arch"`
	// UptimeSeconds is the time since boot.
	UptimeSeconds uint64 `json:"uptimeSeconds"`

	// CPU describes the processor and its current usage.
	CPU CPU `json:"cpu"`
	// Memory describes RAM.
	Memory Usage `json:"memory"`
	// Disk describes the file system that holds the user's home directory,
	// which is where projects are synced.
	Disk Usage `json:"disk"`
	// GPUs lists NVIDIA GPUs, if nvidia-smi is available.
	GPUs []GPU `json:"gpus"`

	// Docker describes the Docker Engine, if it's usable.
	Docker Docker `json:"docker"`
	// Containers lists all containers, running or not.
	Containers []Container `json:"containers"`
}

// CPU describes the processor.
type CPU struct {
	// Model is the processor model name.
	Model string `json:"model"`
	// Cores is the number of logical cores.
	Cores int `json:"cores"`
	// UsagePercent is the share of CPU time in use over a short sample.
	UsagePercent float64 `json:"usagePercent"`
	// Load1, Load5, and Load15 are the load averages.
	Load1  float64 `json:"load1"`
	Load5  float64 `json:"load5"`
	Load15 float64 `json:"load15"`
}

// Usage describes a capacity and how much of it is used.
type Usage struct {
	// TotalBytes is the capacity.
	TotalBytes uint64 `json:"totalBytes"`
	// UsedBytes is the amount in use.
	UsedBytes uint64 `json:"usedBytes"`
	// AvailableBytes is the amount available for new use.
	AvailableBytes uint64 `json:"availableBytes"`
}

// GPU describes one GPU.
type GPU struct {
	// Name is the GPU model.
	Name string `json:"name"`
	// MemoryTotalBytes and MemoryUsedBytes describe GPU memory.
	MemoryTotalBytes uint64 `json:"memoryTotalBytes"`
	MemoryUsedBytes  uint64 `json:"memoryUsedBytes"`
	// UsagePercent is the GPU utilization.
	UsagePercent float64 `json:"usagePercent"`
}

// Docker describes the Docker Engine.
type Docker struct {
	// Available indicates that Docker is installed and usable without sudo.
	Available bool `json:"available"`
	// Version is the engine version.
	Version string `json:"version"`
	// Error explains why Docker isn't available.
	Error string `json:"error,omitempty"`
}

// Container describes one container.
type Container struct {
	// ID is the short container ID.
	ID string `json:"id"`
	// Name is the container name.
	Name string `json:"name"`
	// Image is the image reference.
	Image string `json:"image"`
	// State is the machine-readable state, such as "running" or "exited".
	State string `json:"state"`
	// Status is the human-readable status, such as "Up 2 hours".
	Status string `json:"status"`
	// Project is the Compose project name, if any.
	Project string `json:"project,omitempty"`
	// Service is the Compose service name, if any.
	Service string `json:"service,omitempty"`
	// Ports are the container's ports.
	Ports []Port `json:"ports"`
	// CPUPercent and MemoryBytes are live usage for running containers.
	CPUPercent  float64 `json:"cpuPercent"`
	MemoryBytes uint64  `json:"memoryBytes"`
}

// Port is one container port.
type Port struct {
	// HostIP is the host address the port is published on, if published.
	HostIP string `json:"hostIp,omitempty"`
	// HostPort is the published host port, or zero if not published.
	HostPort uint16 `json:"hostPort,omitempty"`
	// ContainerPort is the port inside the container.
	ContainerPort uint16 `json:"containerPort"`
	// Protocol is "tcp" or "udp".
	Protocol string `json:"protocol"`
}

// script collects everything in one round trip. Its first line is printed
// immediately so that the time to first output reflects connection setup.
// It must stay POSIX sh compatible and print one key=value fact per line.
const script = `echo "hello=1"
export LC_ALL=C
echo "hostname=$(hostname 2>/dev/null)"
if [ -r /etc/os-release ]; then . /etc/os-release; echo "os=$PRETTY_NAME"; else echo "os=$(uname -s)"; fi
echo "kernel=$(uname -r)"
echo "arch=$(uname -m)"
[ -r /proc/uptime ] && echo "uptime=$(cut -d' ' -f1 /proc/uptime)"
[ -r /proc/cpuinfo ] && echo "cpumodel=$(grep -m1 'model name' /proc/cpuinfo | cut -d: -f2-)"
echo "cores=$(nproc 2>/dev/null || getconf _NPROCESSORS_ONLN)"
[ -r /proc/loadavg ] && echo "loadavg=$(cut -d' ' -f1-3 /proc/loadavg)"
if [ -r /proc/stat ]; then
  echo "cpustat1=$(head -n1 /proc/stat)"; sleep 0.5; echo "cpustat2=$(head -n1 /proc/stat)"
fi
if [ -r /proc/meminfo ]; then
  echo "memtotal=$(awk '/^MemTotal:/ {print $2}' /proc/meminfo)"
  echo "memavailable=$(awk '/^MemAvailable:/ {print $2}' /proc/meminfo)"
fi
# macOS, when this computer is the server: the same facts from sysctl and
# vm_stat (memory in KiB, as /proc/meminfo reports it).
if [ "$(uname -s)" = Darwin ]; then
  if [ "$(sw_vers -productName 2>/dev/null)" ]; then echo "os=$(sw_vers -productName) $(sw_vers -productVersion)"; fi
  boot=$(sysctl -n kern.boottime 2>/dev/null | sed -n 's/^{ sec = \([0-9]*\),.*/\1/p')
  [ -n "$boot" ] && echo "uptime=$(( $(date +%s) - boot ))"
  echo "cpumodel=$(sysctl -n machdep.cpu.brand_string 2>/dev/null)"
  echo "loadavg=$(sysctl -n vm.loadavg 2>/dev/null | tr -d '{}' | awk '{print $1, $2, $3}')"
  echo "memtotal=$(( $(sysctl -n hw.memsize 2>/dev/null || echo 0) / 1024 ))"
  vm_stat 2>/dev/null | awk -v page="$(sysctl -n hw.pagesize 2>/dev/null || echo 4096)" '
    /^Pages free/ || /^Pages inactive/ || /^Pages speculative/ || /^Pages purgeable/ { gsub("\\.", "", $NF); free += $NF }
    END { if (free > 0) print "memavailable=" int(free * page / 1024) }'
fi
echo "disk=$(df -Pk "$HOME" 2>/dev/null | awk 'NR==2 {print $2, $3, $4}')"
if command -v nvidia-smi >/dev/null 2>&1; then
  nvidia-smi --query-gpu=name,memory.total,memory.used,utilization.gpu --format=csv,noheader,nounits 2>/dev/null | sed 's/^/gpu=/'
fi
if command -v docker >/dev/null 2>&1; then
  if out=$(docker version --format '{{.Server.Version}}' 2>&1); then
    echo "docker=ok $out"
    docker ps -a --no-trunc=false --format '{"id":{{json .ID}},"name":{{json .Names}},"image":{{json .Image}},"state":{{json .State}},"status":{{json .Status}},"ports":{{json .Ports}},"project":{{json (.Label "com.docker.compose.project")}},"service":{{json (.Label "com.docker.compose.service")}}}' 2>/dev/null | sed 's/^/container=/'
    docker stats --no-stream --format '{"id":{{json .ID}},"cpu":{{json .CPUPerc}},"mem":{{json .MemUsage}}}' 2>/dev/null | sed 's/^/stats=/'
  else
    echo "docker=error $(printf '%s' "$out" | tr '\n' ' ' | cut -c1-300)"
  fi
else
  echo "docker=missing"
fi
`

// Collect inspects server.
func Collect(ctx context.Context, server string) (*Info, error) {
	result, err := remote.Run(ctx, server, script)
	if err != nil {
		return nil, err
	}
	info := Parse(result.Output)
	info.Server = server
	info.CollectedAt = time.Now().UTC()
	info.ConnectMS = result.FirstByte.Milliseconds()
	info.TotalMS = result.Total.Milliseconds()
	return info, nil
}

// Parse converts script output into Info.
func Parse(output string) *Info {
	info := &Info{GPUs: []GPU{}, Containers: []Container{}}
	stats := make(map[string]containerStats)
	var cpuSample1, cpuSample2 string

	for _, line := range strings.Split(output, "\n") {
		key, value, found := strings.Cut(strings.TrimRight(line, "\r"), "=")
		if !found {
			continue
		}
		value = strings.TrimSpace(value)
		switch key {
		case "hostname":
			info.Hostname = value
		case "os":
			info.OS = value
		case "kernel":
			info.Kernel = value
		case "arch":
			info.Arch = value
		case "uptime":
			if seconds, err := strconv.ParseFloat(value, 64); err == nil {
				info.UptimeSeconds = uint64(seconds)
			}
		case "cpumodel":
			info.CPU.Model = strings.Join(strings.Fields(value), " ")
		case "cores":
			info.CPU.Cores, _ = strconv.Atoi(value)
		case "loadavg":
			if fields := strings.Fields(value); len(fields) == 3 {
				info.CPU.Load1, _ = strconv.ParseFloat(fields[0], 64)
				info.CPU.Load5, _ = strconv.ParseFloat(fields[1], 64)
				info.CPU.Load15, _ = strconv.ParseFloat(fields[2], 64)
			}
		case "cpustat1":
			cpuSample1 = value
		case "cpustat2":
			cpuSample2 = value
		case "memtotal":
			info.Memory.TotalBytes = parseKB(value)
		case "memavailable":
			info.Memory.AvailableBytes = parseKB(value)
		case "disk":
			if fields := strings.Fields(value); len(fields) == 3 {
				info.Disk.TotalBytes = parseKB(fields[0])
				info.Disk.UsedBytes = parseKB(fields[1])
				info.Disk.AvailableBytes = parseKB(fields[2])
			}
		case "gpu":
			if gpu, ok := parseGPU(value); ok {
				info.GPUs = append(info.GPUs, gpu)
			}
		case "docker":
			state, detail, _ := strings.Cut(value, " ")
			switch state {
			case "ok":
				info.Docker = Docker{Available: true, Version: detail}
			case "missing":
				info.Docker = Docker{Error: "Docker isn't installed."}
			default:
				info.Docker = Docker{Error: detail}
			}
		case "container":
			if container, ok := parseContainer(value); ok {
				info.Containers = append(info.Containers, container)
			}
		case "stats":
			var raw struct{ ID, CPU, Mem string }
			if json.Unmarshal([]byte(value), &raw) == nil && raw.ID != "" {
				stats[raw.ID] = containerStats{cpu: parsePercent(raw.CPU), memory: parseMemUsage(raw.Mem)}
			}
		}
	}

	if info.Memory.TotalBytes > info.Memory.AvailableBytes {
		info.Memory.UsedBytes = info.Memory.TotalBytes - info.Memory.AvailableBytes
	}
	info.CPU.UsagePercent = cpuUsage(cpuSample1, cpuSample2)
	for i := range info.Containers {
		if s, ok := stats[info.Containers[i].ID]; ok {
			info.Containers[i].CPUPercent = s.cpu
			info.Containers[i].MemoryBytes = s.memory
		}
	}
	return info
}

// containerStats is live usage for one container.
type containerStats struct {
	cpu    float64
	memory uint64
}

// parseKB parses a kibibyte count into bytes.
func parseKB(value string) uint64 {
	kb, _ := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
	return kb * 1024
}

// cpuUsage computes the busy share of CPU time between two "cpu" lines from
// /proc/stat.
func cpuUsage(first, second string) float64 {
	idle1, total1, ok1 := cpuTimes(first)
	idle2, total2, ok2 := cpuTimes(second)
	if !ok1 || !ok2 || total2 <= total1 {
		return 0
	}
	busy := float64((total2 - total1) - (idle2 - idle1))
	return round1(100 * busy / float64(total2-total1))
}

// cpuTimes extracts idle (idle + iowait) and total jiffies from a /proc/stat
// "cpu" line.
func cpuTimes(line string) (idle, total uint64, ok bool) {
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, false
	}
	for i, field := range fields[1:] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		// Skip guest time, which is already included in user time.
		if i >= 8 {
			break
		}
		total += value
		if i == 3 || i == 4 {
			idle += value
		}
	}
	return idle, total, true
}

// parseGPU parses one nvidia-smi CSV line (name, memory total MiB, memory used
// MiB, utilization percent).
func parseGPU(value string) (GPU, bool) {
	fields := strings.Split(value, ",")
	if len(fields) != 4 {
		return GPU{}, false
	}
	mib := func(text string) uint64 {
		n, _ := strconv.ParseUint(strings.TrimSpace(text), 10, 64)
		return n * 1024 * 1024
	}
	usage, _ := strconv.ParseFloat(strings.TrimSpace(fields[3]), 64)
	return GPU{
		Name:             strings.TrimSpace(fields[0]),
		MemoryTotalBytes: mib(fields[1]),
		MemoryUsedBytes:  mib(fields[2]),
		UsagePercent:     usage,
	}, true
}

// parseContainer parses one container JSON line.
func parseContainer(value string) (Container, bool) {
	var raw struct {
		ID, Name, Image, State, Status, Ports, Project, Service string
	}
	if err := json.Unmarshal([]byte(value), &raw); err != nil || raw.ID == "" {
		return Container{}, false
	}
	return Container{
		ID:      raw.ID,
		Name:    raw.Name,
		Image:   raw.Image,
		State:   raw.State,
		Status:  raw.Status,
		Project: raw.Project,
		Service: raw.Service,
		Ports:   ParsePorts(raw.Ports),
	}, true
}

// ParsePorts parses Docker's port summary, such as
// "127.0.0.1:3000->3000/tcp, [::]:8080->80/tcp, 5432/tcp". Duplicate entries
// for the IPv4 and IPv6 wildcard addresses are merged.
func ParsePorts(summary string) []Port {
	ports := []Port{}
	seen := make(map[string]bool)
	for _, entry := range strings.Split(summary, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		mapping, protocol, _ := strings.Cut(entry, "/")
		var port Port
		port.Protocol = protocol
		if host, container, published := strings.Cut(mapping, "->"); published {
			colon := strings.LastIndexByte(host, ':')
			if colon < 0 {
				continue
			}
			port.HostIP = strings.Trim(host[:colon], "[]")
			port.HostPort = parsePortNumber(host[colon+1:])
			port.ContainerPort = parsePortNumber(container)
		} else {
			port.ContainerPort = parsePortNumber(mapping)
		}
		if port.ContainerPort == 0 {
			continue
		}
		hostKey := port.HostIP
		if hostKey == "::" {
			hostKey = "0.0.0.0"
		}
		key := hostKey + "|" + strconv.Itoa(int(port.HostPort)) + "|" + strconv.Itoa(int(port.ContainerPort)) + "|" + port.Protocol
		if seen[key] {
			continue
		}
		seen[key] = true
		ports = append(ports, port)
	}
	return ports
}

// parsePortNumber parses a port, taking the first port of a range.
func parsePortNumber(text string) uint16 {
	start, _, _ := strings.Cut(strings.TrimSpace(text), "-")
	port, err := strconv.ParseUint(start, 10, 16)
	if err != nil {
		return 0
	}
	return uint16(port)
}

// parsePercent parses a percentage like "1.25%".
func parsePercent(text string) float64 {
	value, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(text), "%"), 64)
	return value
}

// parseMemUsage parses the used part of a docker stats memory column, such as
// "41.2MiB / 23.35GiB".
func parseMemUsage(text string) uint64 {
	used, _, _ := strings.Cut(text, "/")
	return parseSize(strings.TrimSpace(used))
}

// parseSize parses sizes like "41.2MiB", "1.5GiB", "512KiB", or "900B".
func parseSize(text string) uint64 {
	units := []struct {
		suffix string
		factor float64
	}{
		{"TiB", 1 << 40}, {"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10},
		{"TB", 1e12}, {"GB", 1e9}, {"MB", 1e6}, {"kB", 1e3}, {"B", 1},
	}
	for _, unit := range units {
		if strings.HasSuffix(text, unit.suffix) {
			value, err := strconv.ParseFloat(strings.TrimSuffix(text, unit.suffix), 64)
			if err != nil {
				return 0
			}
			return uint64(value * unit.factor)
		}
	}
	return 0
}

// round1 rounds to one decimal place.
func round1(value float64) float64 {
	return float64(int64(value*10+0.5)) / 10
}
