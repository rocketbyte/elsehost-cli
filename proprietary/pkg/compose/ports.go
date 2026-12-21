// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package compose

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	// maximumRangeLength is the largest port range that will be expanded into
	// individual mappings. Larger ranges are almost always a mistake for a
	// development project and would create an unreasonable number of
	// forwarding sessions.
	maximumRangeLength = 100
)

// PortMapping describes a single container port and how it is published on
// the host running Docker.
type PortMapping struct {
	// HostIP is the host address that the port is published on. An empty
	// value means all interfaces.
	HostIP string
	// Published is the host port. Zero means that the port is not published
	// at a fixed host port (either not published at all or published at a
	// port chosen by Docker).
	Published uint16
	// Target is the container port.
	Target uint16
	// Protocol is the transport protocol, normally "tcp" or "udp".
	Protocol string
}

// IsPublished indicates whether or not the mapping has a fixed host port.
func (m PortMapping) IsPublished() bool {
	return m.Published != 0
}

// IsAllInterfaces indicates whether or not the mapping is published on every
// network interface of the host, which exposes it beyond the host itself.
func (m PortMapping) IsAllInterfaces() bool {
	return m.HostIP == "" || m.HostIP == "0.0.0.0" || m.HostIP == "::"
}

// parsePortEntry parses one entry of a service's ports list, which may use
// either the short (string or integer) or long (mapping) syntax.
func parsePortEntry(entry any, lookup LookupFunc) ([]PortMapping, error) {
	switch value := entry.(type) {
	case int:
		// A bare integer is a container port with no fixed host port.
		port, err := parsePort(strconv.Itoa(value))
		if err != nil {
			return nil, err
		}
		return []PortMapping{{Target: port, Protocol: "tcp"}}, nil
	case string:
		expanded, err := interpolate(value, lookup)
		if err != nil {
			return nil, err
		}
		return parseShortPortSyntax(expanded)
	case map[string]any:
		return parseLongPortSyntax(value, lookup)
	default:
		return nil, fmt.Errorf("unsupported port entry: %v", entry)
	}
}

// parseShortPortSyntax parses the short port syntax, which has the form
// [[HOST_IP:]HOST_PORT:]CONTAINER_PORT[/PROTOCOL], where either port may be a
// range and an IPv6 host address must be enclosed in square brackets.
func parseShortPortSyntax(value string) ([]PortMapping, error) {
	spec := strings.TrimSpace(value)

	// Split off the protocol.
	protocol := "tcp"
	if slash := strings.LastIndexByte(spec, '/'); slash >= 0 {
		protocol = strings.ToLower(spec[slash+1:])
		spec = spec[:slash]
	}

	// Split off a bracketed IPv6 address, if any.
	var hostIP string
	if strings.HasPrefix(spec, "[") {
		end := strings.Index(spec, "]:")
		if end < 0 {
			return nil, fmt.Errorf("invalid port specification %q", value)
		}
		hostIP, spec = spec[1:end], spec[end+2:]
	}

	// Split the remaining components.
	var hostPorts, containerPorts string
	parts := strings.Split(spec, ":")
	switch {
	case len(parts) == 1:
		containerPorts = parts[0]
	case len(parts) == 2:
		hostPorts, containerPorts = parts[0], parts[1]
	case len(parts) == 3 && hostIP == "":
		hostIP, hostPorts, containerPorts = parts[0], parts[1], parts[2]
	default:
		return nil, fmt.Errorf("invalid port specification %q", value)
	}

	return expandPortRanges(hostIP, hostPorts, containerPorts, protocol, value)
}

// parseLongPortSyntax parses the long (mapping) port syntax.
func parseLongPortSyntax(value map[string]any, lookup LookupFunc) ([]PortMapping, error) {
	// Extract a field as a string, interpolating it if it's a string.
	field := func(name string) (string, error) {
		switch v := value[name].(type) {
		case nil:
			return "", nil
		case int:
			return strconv.Itoa(v), nil
		case string:
			return interpolate(v, lookup)
		default:
			return "", fmt.Errorf("invalid value for port field %q: %v", name, v)
		}
	}

	target, err := field("target")
	if err != nil {
		return nil, err
	} else if target == "" {
		return nil, fmt.Errorf("port mapping is missing a target: %v", value)
	}
	published, err := field("published")
	if err != nil {
		return nil, err
	}
	hostIP, err := field("host_ip")
	if err != nil {
		return nil, err
	}
	protocol, err := field("protocol")
	if err != nil {
		return nil, err
	}
	if protocol == "" {
		protocol = "tcp"
	}

	return expandPortRanges(hostIP, published, target, strings.ToLower(protocol), fmt.Sprint(value))
}

// expandPortRanges converts host and container port specifications (each a
// single port or a START-END range) into individual mappings.
func expandPortRanges(hostIP, hostPorts, containerPorts, protocol, original string) ([]PortMapping, error) {
	containerStart, containerEnd, err := parsePortRange(containerPorts)
	if err != nil {
		return nil, fmt.Errorf("invalid container port in %q: %w", original, err)
	}

	// Without a host port, nothing is published at a fixed port.
	if hostPorts == "" {
		return mappingsForRange(hostIP, 0, containerStart, containerEnd, protocol), nil
	}

	hostStart, hostEnd, err := parsePortRange(hostPorts)
	if err != nil {
		return nil, fmt.Errorf("invalid host port in %q: %w", original, err)
	}

	// A host range with a single container port means that Docker picks one
	// free port from the range, so there's no fixed host port.
	hostLength := int(hostEnd) - int(hostStart)
	containerLength := int(containerEnd) - int(containerStart)
	if hostLength > 0 && containerLength == 0 {
		return mappingsForRange(hostIP, 0, containerStart, containerEnd, protocol), nil
	}
	if hostLength != containerLength {
		return nil, fmt.Errorf("host and container port ranges differ in length in %q", original)
	}

	return mappingsForRange(hostIP, hostStart, containerStart, containerEnd, protocol), nil
}

// mappingsForRange creates one mapping per container port in the range. If
// hostStart is zero, the mappings have no fixed host port.
func mappingsForRange(hostIP string, hostStart, containerStart, containerEnd uint16, protocol string) []PortMapping {
	var result []PortMapping
	for offset := 0; int(containerStart)+offset <= int(containerEnd); offset++ {
		var published uint16
		if hostStart != 0 {
			published = hostStart + uint16(offset)
		}
		result = append(result, PortMapping{
			HostIP:    hostIP,
			Published: published,
			Target:    containerStart + uint16(offset),
			Protocol:  protocol,
		})
	}
	return result
}

// parsePortRange parses a single port or a START-END range.
func parsePortRange(value string) (uint16, uint16, error) {
	startText, endText, isRange := strings.Cut(strings.TrimSpace(value), "-")
	start, err := parsePort(startText)
	if err != nil {
		return 0, 0, err
	}
	if !isRange {
		return start, start, nil
	}
	end, err := parsePort(endText)
	if err != nil {
		return 0, 0, err
	}
	if end < start {
		return 0, 0, fmt.Errorf("port range %q is reversed", value)
	}
	if int(end)-int(start)+1 > maximumRangeLength {
		return 0, 0, fmt.Errorf("port range %q is longer than %d ports", value, maximumRangeLength)
	}
	return start, end, nil
}

// parsePort parses a single port number in the range 1-65535.
func parsePort(value string) (uint16, error) {
	port, err := strconv.ParseUint(strings.TrimSpace(value), 10, 16)
	if err != nil || port == 0 {
		return 0, fmt.Errorf("invalid port %q", value)
	}
	return uint16(port), nil
}
