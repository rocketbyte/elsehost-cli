// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package compose

import (
	"fmt"
	"strings"
)

// MountType identifies the kind of a service mount.
type MountType uint8

const (
	// MountTypeBind is a host path mounted into the container.
	MountTypeBind MountType = iota
	// MountTypeVolume is a named or anonymous Docker volume.
	MountTypeVolume
)

// Mount describes a single service mount.
type Mount struct {
	// Type is the mount type.
	Type MountType
	// Source is the host path (for binds, exactly as written in the file and
	// therefore usually relative to the project directory) or the volume name
	// (for volumes, empty if the volume is anonymous).
	Source string
	// Target is the path inside the container.
	Target string
}

// parseVolumeEntry parses one entry of a service's volumes list, which may use
// either the short (string) or long (mapping) syntax. It returns false if the
// entry is a mount type that Offload doesn't care about (such as tmpfs).
func parseVolumeEntry(entry any, lookup LookupFunc) (Mount, bool, error) {
	switch value := entry.(type) {
	case string:
		expanded, err := interpolate(value, lookup)
		if err != nil {
			return Mount{}, false, err
		}
		mount, err := parseShortVolumeSyntax(expanded)
		return mount, err == nil, err
	case map[string]any:
		return parseLongVolumeSyntax(value, lookup)
	default:
		return Mount{}, false, fmt.Errorf("unsupported volume entry: %v", entry)
	}
}

// parseShortVolumeSyntax parses the short volume syntax, which has the form
// [SOURCE:]TARGET[:MODE].
func parseShortVolumeSyntax(value string) (Mount, error) {
	parts := splitVolumeSpec(value)
	switch len(parts) {
	case 1:
		return Mount{Type: MountTypeVolume, Target: parts[0]}, nil
	case 2, 3:
		source, target := parts[0], parts[1]
		if isHostPath(source) {
			return Mount{Type: MountTypeBind, Source: source, Target: target}, nil
		}
		return Mount{Type: MountTypeVolume, Source: source, Target: target}, nil
	default:
		return Mount{}, fmt.Errorf("invalid volume specification %q", value)
	}
}

// splitVolumeSpec splits a short volume specification on colons while keeping
// Windows drive letters (as in C:\project:/app) attached to their path.
func splitVolumeSpec(value string) []string {
	var parts []string
	for value != "" {
		index := strings.IndexByte(value, ':')
		if index == 1 && len(value) > 2 && (value[2] == '\\' || value[2] == '/') && isLetter(value[0]) {
			// This colon belongs to a drive letter, so look for the next one.
			next := strings.IndexByte(value[2:], ':')
			if next < 0 {
				index = -1
			} else {
				index = next + 2
			}
		}
		if index < 0 {
			parts = append(parts, value)
			break
		}
		parts = append(parts, value[:index])
		value = value[index+1:]
	}
	return parts
}

// parseLongVolumeSyntax parses the long (mapping) volume syntax.
func parseLongVolumeSyntax(value map[string]any, lookup LookupFunc) (Mount, bool, error) {
	field := func(name string) (string, error) {
		switch v := value[name].(type) {
		case nil:
			return "", nil
		case string:
			return interpolate(v, lookup)
		default:
			return "", fmt.Errorf("invalid value for volume field %q: %v", name, v)
		}
	}

	kind, err := field("type")
	if err != nil {
		return Mount{}, false, err
	}
	source, err := field("source")
	if err != nil {
		return Mount{}, false, err
	}
	target, err := field("target")
	if err != nil {
		return Mount{}, false, err
	} else if target == "" {
		return Mount{}, false, fmt.Errorf("volume mount is missing a target: %v", value)
	}

	switch kind {
	case "bind":
		return Mount{Type: MountTypeBind, Source: source, Target: target}, true, nil
	case "volume", "":
		return Mount{Type: MountTypeVolume, Source: source, Target: target}, true, nil
	default:
		// Other types (tmpfs, npipe, cluster, image) don't affect syncing.
		return Mount{}, false, nil
	}
}

// isHostPath indicates whether or not a short-syntax volume source refers to a
// host path rather than a named volume. Compose treats sources that start with
// ".", "/", or "~" (or a Windows drive letter) as host paths.
func isHostPath(source string) bool {
	if source == "" {
		return false
	}
	switch source[0] {
	case '.', '/', '~', '\\':
		return true
	}
	return len(source) >= 2 && source[1] == ':' && isLetter(source[0])
}

// isLetter indicates whether or not b is an ASCII letter.
func isLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
