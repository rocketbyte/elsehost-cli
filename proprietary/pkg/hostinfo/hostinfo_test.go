// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package hostinfo

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// sampleOutput resembles real output from an Ubuntu server with Docker.
const sampleOutput = `hello=1
hostname=homelab
os=Ubuntu 24.04.3 LTS
kernel=7.0.0-44-generic
arch=x86_64
uptime=93784.21
cpumodel= Intel(R) Core(TM) i5-6500   CPU @ 3.20GHz
cores=4
loadavg=0.52 0.40 0.31
cpustat1=cpu  1000 0 500 8000 500 0 0 0 0 0
cpustat2=cpu  1100 0 550 8300 550 0 0 0 0 0
memtotal=24485000
memavailable=22000000
disk=114000000 53000000 55000000
gpu=NVIDIA GeForce RTX 3060, 12288, 1024, 7
docker=ok 28.5.0
container={"id":"a1b2c3","name":"offload-demo-web-1","image":"node:22-alpine","state":"running","status":"Up 2 hours","ports":"127.0.0.1:3000->3000/tcp","project":"offload-demo","service":"web"}
container={"id":"d4e5f6","name":"database","image":"postgres:17","state":"running","status":"Up 3 days","ports":"5432/tcp","project":"","service":""}
container={"id":"0a0b0c","name":"old-job","image":"alpine","state":"exited","status":"Exited (0) 2 days ago","ports":"","project":"","service":""}
stats={"id":"a1b2c3","cpu":"0.25%","mem":"41.2MiB / 23.35GiB"}
stats={"id":"d4e5f6","cpu":"1.50%","mem":"1.5GiB / 23.35GiB"}
`

func TestParse(t *testing.T) {
	info := Parse(sampleOutput)

	if info.Hostname != "homelab" || info.OS != "Ubuntu 24.04.3 LTS" || info.Arch != "x86_64" {
		t.Errorf("unexpected identity: %+v", info)
	}
	if info.UptimeSeconds != 93784 {
		t.Errorf("uptime is %d", info.UptimeSeconds)
	}
	if info.CPU.Model != "Intel(R) Core(TM) i5-6500 CPU @ 3.20GHz" || info.CPU.Cores != 4 {
		t.Errorf("unexpected CPU: %+v", info.CPU)
	}
	if info.CPU.Load1 != 0.52 || info.CPU.Load15 != 0.31 {
		t.Errorf("unexpected load: %+v", info.CPU)
	}
	// Between samples: total +500, idle (idle + iowait) +350, so 30% busy.
	if info.CPU.UsagePercent != 30 {
		t.Errorf("CPU usage is %v, expected 30", info.CPU.UsagePercent)
	}
	if info.Memory.TotalBytes != 24485000*1024 || info.Memory.UsedBytes != (24485000-22000000)*1024 {
		t.Errorf("unexpected memory: %+v", info.Memory)
	}
	if info.Disk.AvailableBytes != 55000000*1024 {
		t.Errorf("unexpected disk: %+v", info.Disk)
	}
	if len(info.GPUs) != 1 || info.GPUs[0].Name != "NVIDIA GeForce RTX 3060" || info.GPUs[0].MemoryTotalBytes != 12288<<20 {
		t.Errorf("unexpected GPUs: %+v", info.GPUs)
	}
	if !info.Docker.Available || info.Docker.Version != "28.5.0" {
		t.Errorf("unexpected Docker: %+v", info.Docker)
	}
	if len(info.Containers) != 3 {
		t.Fatalf("expected 3 containers, got %d", len(info.Containers))
	}
	web := info.Containers[0]
	if web.Project != "offload-demo" || web.Service != "web" || web.CPUPercent != 0.25 || web.MemoryBytes != parseSize("41.2MiB") || web.MemoryBytes == 0 {
		t.Errorf("unexpected web container: %+v", web)
	}
	if diff := cmp.Diff([]Port{{HostIP: "127.0.0.1", HostPort: 3000, ContainerPort: 3000, Protocol: "tcp"}}, web.Ports); diff != "" {
		t.Errorf("web ports mismatch (-expected +actual):\n%s", diff)
	}
	if info.Containers[2].State != "exited" || len(info.Containers[2].Ports) != 0 {
		t.Errorf("unexpected exited container: %+v", info.Containers[2])
	}
}

func TestParseDockerUnavailable(t *testing.T) {
	info := Parse("hello=1\ndocker=error permission denied while trying to connect\n")
	if info.Docker.Available || info.Docker.Error == "" {
		t.Errorf("expected Docker to be unavailable with an error: %+v", info.Docker)
	}
	if info.Containers == nil || info.GPUs == nil {
		t.Error("lists should be empty, not nil, so they encode as []")
	}
}

func TestParsePorts(t *testing.T) {
	tests := map[string][]Port{
		"": {},
		"0.0.0.0:8080->80/tcp, [::]:8080->80/tcp": {
			{HostIP: "0.0.0.0", HostPort: 8080, ContainerPort: 80, Protocol: "tcp"},
		},
		"127.0.0.1:3000->3000/tcp, 9229/tcp": {
			{HostIP: "127.0.0.1", HostPort: 3000, ContainerPort: 3000, Protocol: "tcp"},
			{ContainerPort: 9229, Protocol: "tcp"},
		},
		"0.0.0.0:5353->53/udp": {
			{HostIP: "0.0.0.0", HostPort: 5353, ContainerPort: 53, Protocol: "udp"},
		},
		"0.0.0.0:9000-9001->9000-9001/tcp": {
			{HostIP: "0.0.0.0", HostPort: 9000, ContainerPort: 9000, Protocol: "tcp"},
		},
	}
	for input, expected := range tests {
		if diff := cmp.Diff(expected, ParsePorts(input)); diff != "" {
			t.Errorf("ParsePorts(%q) mismatch (-expected +actual):\n%s", input, diff)
		}
	}
}

func TestParseSize(t *testing.T) {
	tests := map[string]uint64{
		"900B": 900, "512KiB": 512 << 10, "1.5GiB": 3 << 29,
		"2GB": 2e9, "garbage": 0,
	}
	for input, expected := range tests {
		if got := parseSize(input); got != expected {
			t.Errorf("parseSize(%q) = %d, expected %d", input, got, expected)
		}
	}
}
