// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package manifest

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// MarshalOptions control how a manifest is written.
type MarshalOptions struct {
	// Header is text written as comments before the manifest.
	Header string
	// Footer is text written as comments after the manifest.
	Footer string
	// Comments are end-of-line comments, keyed by field path (such as
	// "services.web.ports"). A comment on a list or mapping goes on the
	// line that names it.
	Comments map[string]string
}

// Marshal writes a manifest as YAML with two-space indentation.
func Marshal(m *Manifest, options MarshalOptions) ([]byte, error) {
	var root yaml.Node
	if err := root.Encode(m); err != nil {
		return nil, fmt.Errorf("unable to encode the manifest: %w", err)
	}
	quotePorts(&root)
	for fieldPath, comment := range options.Comments {
		attachComment(&root, parsePath(fieldPath), comment)
	}

	var body bytes.Buffer
	encoder := yaml.NewEncoder(&body)
	encoder.SetIndent(2)
	if err := encoder.Encode(&root); err != nil {
		return nil, fmt.Errorf("unable to write the manifest: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("unable to write the manifest: %w", err)
	}

	var out bytes.Buffer
	writeComments(&out, options.Header)
	if options.Header != "" {
		out.WriteByte('\n')
	}
	out.Write(spaceSections(body.Bytes()))
	if options.Footer != "" {
		out.WriteByte('\n')
		writeComments(&out, options.Footer)
	}
	return out.Bytes(), nil
}

// writeComments writes text as YAML comment lines.
func writeComments(out *bytes.Buffer, text string) {
	if text == "" {
		return
	}
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		if line == "" {
			out.WriteString("#\n")
		} else {
			out.WriteString("# " + line + "\n")
		}
	}
}

// spaceSections adds a blank line before each block section (hooks, sync,
// and services) and between services, which makes long manifests easier to
// scan.
func spaceSections(body []byte) []byte {
	lines := strings.Split(string(body), "\n")
	var out []string
	inServices := false
	for i, line := range lines {
		topLevel := line != "" && line[0] != ' ' && line[0] != '#' && line[0] != '-'
		section := topLevel && (strings.HasPrefix(line, "hooks:") || strings.HasPrefix(line, "sync:") || strings.HasPrefix(line, "services:"))
		service := inServices && strings.HasPrefix(line, "  ") && len(line) > 2 && line[2] != ' ' && line[2] != '#' && line[2] != '-'
		if i > 0 && (section || service && !strings.HasPrefix(lines[i-1], "services:")) {
			out = append(out, "")
		}
		if topLevel {
			inServices = strings.HasPrefix(line, "services:")
		}
		out = append(out, line)
	}
	return []byte(strings.Join(out, "\n"))
}

// quotePorts double-quotes port mappings. YAML 1.1 parsers read an unquoted
// "8080:3000" as a base-60 number, so ports are always written quoted.
func quotePorts(root *yaml.Node) {
	document := root
	if document.Kind == yaml.DocumentNode && len(document.Content) > 0 {
		document = document.Content[0]
	}
	services := mappingValue(document, "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return
	}
	for i := 1; i < len(services.Content); i += 2 {
		if ports := mappingValue(services.Content[i], "ports"); ports != nil {
			for _, port := range ports.Content {
				port.Style = yaml.DoubleQuotedStyle
			}
		}
	}
}

// mappingValue returns the value for a key in a mapping node, or nil.
func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

// pathSegmentPattern matches one segment of a field path: a key, or an index
// in brackets.
var pathSegmentPattern = regexp.MustCompile(`[^.\[\]]+|\[\d+\]`)

// parsePath splits "services.web.ports[0]" into keys and indexes.
func parsePath(fieldPath string) []any {
	var segments []any
	for _, match := range pathSegmentPattern.FindAllString(fieldPath, -1) {
		if strings.HasPrefix(match, "[") {
			index, _ := strconv.Atoi(strings.Trim(match, "[]"))
			segments = append(segments, index)
		} else {
			segments = append(segments, match)
		}
	}
	return segments
}

// attachComment sets an end-of-line comment on the node at a path. Scalars
// carry it themselves; lists and mappings carry it on their key.
func attachComment(root *yaml.Node, segments []any, comment string) {
	node := root
	if node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		node = node.Content[0]
	}
	var key *yaml.Node
	text := "# " + comment
segments:
	for _, segment := range segments {
		switch value := segment.(type) {
		case string:
			if node.Kind != yaml.MappingNode {
				return
			}
			var next *yaml.Node
			for i := 0; i+1 < len(node.Content); i += 2 {
				if node.Content[i].Value == value {
					key, next = node.Content[i], node.Content[i+1]
					break
				}
			}
			if next == nil {
				// The field isn't set (such as a service without ports), so
				// the comment goes on the closest line that is, naming the
				// field.
				if key == nil {
					return
				}
				// Keep a leading marker such as "TODO(elsehost):" first.
				marker, rest, found := strings.Cut(comment, "): ")
				if found && !strings.ContainsAny(marker, " :") {
					text = "# " + marker + "): " + value + ": " + rest
				} else {
					text = "# " + value + ": " + comment
				}
				break segments
			}
			node = next
		case int:
			if node.Kind != yaml.SequenceNode || value >= len(node.Content) {
				return
			}
			key, node = nil, node.Content[value]
		}
	}
	switch {
	case node.Kind == yaml.ScalarNode && !strings.Contains(node.Value, "\n"):
		node.LineComment = text
	case key != nil:
		key.LineComment = text
	}
}
