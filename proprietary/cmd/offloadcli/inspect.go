// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/dustin/go-humanize"
	"github.com/spf13/cobra"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/hostinfo"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/remote"
)

// inspectTimeout bounds a single inspection.
const inspectTimeout = 45 * time.Second

// inspectMain is the entry point for the inspect command.
func inspectMain(command *cobra.Command, arguments []string) error {
	out := command.OutOrStdout()
	server := arguments[0]
	if inspectConfiguration.json {
		command.SilenceErrors = true
	}

	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	info, err := hostinfo.Collect(ctx, server)
	if err != nil {
		detail, fix := remote.Explain(server, err)
		err = fmt.Errorf("%s %s", detail, fix)
		if inspectConfiguration.json {
			return jsonFailure(out, err)
		}
		return err
	}
	if inspectConfiguration.json {
		return writeJSON(out, info)
	}

	// Print a human-readable summary.
	fmt.Fprintf(out, "%s (%s, %s)\n", info.Hostname, info.OS, info.Arch)
	fmt.Fprintf(out, "  Connection  %d ms to first response, %d ms total\n", info.ConnectMS, info.TotalMS)
	fmt.Fprintf(out, "  Uptime      %s\n", humanize.RelTime(time.Now().Add(-time.Duration(info.UptimeSeconds)*time.Second), time.Now(), "", ""))
	fmt.Fprintf(out, "  CPU         %s, %d cores, %.1f%% in use, load %.2f\n", info.CPU.Model, info.CPU.Cores, info.CPU.UsagePercent, info.CPU.Load1)
	fmt.Fprintf(out, "  Memory      %s of %s used\n", humanize.IBytes(info.Memory.UsedBytes), humanize.IBytes(info.Memory.TotalBytes))
	fmt.Fprintf(out, "  Disk        %s free of %s\n", humanize.IBytes(info.Disk.AvailableBytes), humanize.IBytes(info.Disk.TotalBytes))
	for _, gpu := range info.GPUs {
		fmt.Fprintf(out, "  GPU         %s, %s, %.0f%% in use\n", gpu.Name, humanize.IBytes(gpu.MemoryTotalBytes), gpu.UsagePercent)
	}
	if !info.Docker.Available {
		fmt.Fprintf(out, "  Docker      unavailable: %s\n", info.Docker.Error)
		return nil
	}
	fmt.Fprintf(out, "  Docker      %s, %d containers\n\n", info.Docker.Version, len(info.Containers))

	table := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(table, "NAME\tSTATE\tPROJECT\tPORTS\tCPU\tMEMORY")
	for _, container := range info.Containers {
		var ports []string
		for _, port := range container.Ports {
			if port.HostPort != 0 {
				ports = append(ports, fmt.Sprintf("%d->%d/%s", port.HostPort, port.ContainerPort, port.Protocol))
			} else {
				ports = append(ports, fmt.Sprintf("%d/%s", port.ContainerPort, port.Protocol))
			}
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%.1f%%\t%s\n", container.Name, container.State, container.Project,
			strings.Join(ports, ", "), container.CPUPercent, humanize.IBytes(container.MemoryBytes))
	}
	return table.Flush()
}

// InspectCommand is the inspect command.
var InspectCommand = &cobra.Command{
	Use:          "inspect <server>",
	Short:        "Show a server's specs, resource usage, and containers",
	Args:         cobra.ExactArgs(1),
	RunE:         inspectMain,
	SilenceUsage: true,
}

// inspectConfiguration stores configuration for the inspect command.
var inspectConfiguration struct {
	// help indicates whether or not to show help information and exit.
	help bool
	// json indicates whether or not to print machine-readable output.
	json bool
}

func init() {
	flags := InspectCommand.Flags()
	flags.SortFlags = false
	flags.BoolVarP(&inspectConfiguration.help, "help", "h", false, "Show help information")
	flags.BoolVar(&inspectConfiguration.json, "json", false, "Print results as JSON")
}
