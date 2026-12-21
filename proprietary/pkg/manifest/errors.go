// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package manifest

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Problem is one thing wrong with a manifest.
type Problem struct {
	// Path is the field, such as "services.web.ports[0]", or empty for the
	// file as a whole.
	Path string `json:"path,omitempty"`
	// Line is the 1-based line number, or zero if unknown.
	Line int `json:"line,omitempty"`
	// Message describes the problem and, where possible, how to fix it.
	Message string `json:"message"`
	// segments is Path, split into keys and indexes, for finding the line.
	segments []any
}

// String formats the problem as "line 3: services.web: message".
func (p Problem) String() string {
	var builder strings.Builder
	if p.Line > 0 {
		fmt.Fprintf(&builder, "line %d: ", p.Line)
	}
	if p.Path != "" {
		builder.WriteString(p.Path)
		builder.WriteString(": ")
	}
	builder.WriteString(p.Message)
	return builder.String()
}

// Error lists the problems found in a manifest.
type Error struct {
	// Problems are the problems, in file order where known.
	Problems []Problem
}

// Error implements error.
func (e *Error) Error() string {
	if len(e.Problems) == 1 {
		return DisplayName + ": " + e.Problems[0].String()
	}
	var builder strings.Builder
	fmt.Fprintf(&builder, "%s has %d problems:", DisplayName, len(e.Problems))
	for _, problem := range e.Problems {
		builder.WriteString("\n  ")
		builder.WriteString(problem.String())
	}
	return builder.String()
}

// Problems returns the problems in err if it's (or wraps) an *Error.
func Problems(err error) []Problem {
	var manifestError *Error
	if errors.As(err, &manifestError) {
		return manifestError.Problems
	}
	return nil
}

// newProblem creates a problem at a path given as keys and indexes.
func newProblem(message string, segments ...any) Problem {
	return Problem{Path: formatPath(segments), Message: message, segments: segments}
}

// formatPath formats path segments as "services.web.ports[0]".
func formatPath(segments []any) string {
	var builder strings.Builder
	for _, segment := range segments {
		switch value := segment.(type) {
		case int:
			fmt.Fprintf(&builder, "[%d]", value)
		case string:
			if builder.Len() > 0 {
				builder.WriteByte('.')
			}
			builder.WriteString(value)
		}
	}
	return builder.String()
}

// lineOf finds the line of the deepest node along a path. Mapping keys
// report the key's line, so that "services.web" points at "web:".
func lineOf(node *yaml.Node, segments []any) int {
	line := node.Line
	for _, segment := range segments {
		var next *yaml.Node
		switch value := segment.(type) {
		case string:
			if node.Kind != yaml.MappingNode {
				return line
			}
			for i := 0; i+1 < len(node.Content); i += 2 {
				if node.Content[i].Value == value {
					line, next = node.Content[i].Line, node.Content[i+1]
					break
				}
			}
		case int:
			if node.Kind != yaml.SequenceNode || value >= len(node.Content) {
				return line
			}
			next = node.Content[value]
			line = next.Line
		}
		if next == nil {
			return line
		}
		node = next
	}
	return line
}

var (
	// lineMessagePattern matches YAML errors that start with a line number.
	lineMessagePattern = regexp.MustCompile(`^(?:yaml: )?line (\d+): (.*)$`)
	// embeddedLinePattern finds a line number inside other YAML messages,
	// such as syntax errors.
	embeddedLinePattern = regexp.MustCompile(`\bline (\d+)\b`)
	// unknownFieldPattern matches the YAML library's unknown field errors.
	unknownFieldPattern = regexp.MustCompile(`^field (\S+) not found in type \S+$`)
	// typeMismatchPattern matches the YAML library's type errors.
	typeMismatchPattern = regexp.MustCompile("^cannot (?:unmarshal|construct) !!(\\w+) `(.*)` into (\\S+)$")
)

// syntaxProblems converts a YAML syntax error into problems.
func syntaxProblems(err error) []Problem {
	return []Problem{parseMessage(strings.TrimPrefix(err.Error(), "yaml: "))}
}

// loadProblems converts decoding errors into problems, one per error.
func loadProblems(err error) []Problem {
	var messages []string
	var collect func(error)
	collect = func(err error) {
		var loadErrors *yaml.LoadErrors
		if errors.As(err, &loadErrors) && len(loadErrors.Errors) > 0 {
			for _, inner := range loadErrors.Errors {
				collect(inner)
			}
			return
		}
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			for _, inner := range joined.Unwrap() {
				collect(inner)
			}
			return
		}
		if loadError, ok := err.(*yaml.LoadError); ok {
			// Nested errors from custom unmarshalers already carry a line.
			if inner := loadError.Err.Error(); lineMessagePattern.MatchString(inner) {
				collect(loadError.Err)
				return
			}
		}
		messages = append(messages, err.Error())
	}
	collect(err)

	problems := make([]Problem, 0, len(messages))
	seen := make(map[string]bool)
	for _, message := range messages {
		if seen[message] {
			continue
		}
		seen[message] = true
		problems = append(problems, parseMessage(message))
	}
	return problems
}

// parseMessage turns a YAML library message into a problem with a line and a
// clearer message.
func parseMessage(message string) Problem {
	problem := Problem{Message: message}
	if match := lineMessagePattern.FindStringSubmatch(message); match != nil {
		problem.Line, _ = strconv.Atoi(match[1])
		problem.Message = match[2]
	} else if match := embeddedLinePattern.FindStringSubmatch(message); match != nil {
		problem.Line, _ = strconv.Atoi(match[1])
	}
	if match := unknownFieldPattern.FindStringSubmatch(problem.Message); match != nil {
		problem.Message = fmt.Sprintf("unknown field %q (check its spelling and indentation)", match[1])
	} else if match := typeMismatchPattern.FindStringSubmatch(problem.Message); match != nil {
		problem.Message = fmt.Sprintf("%q isn't valid here: expected %s", match[2], describeType(match[3]))
	}
	return problem
}

// describeType names a Go type in terms a manifest author understands.
func describeType(goType string) string {
	switch {
	case strings.HasPrefix(goType, "[]"):
		return "a list"
	case strings.HasPrefix(goType, "map["):
		return "a mapping"
	case goType == "bool" || goType == "*bool":
		return "true or false"
	case strings.HasPrefix(goType, "int") || strings.HasPrefix(goType, "uint"):
		return "a number"
	case goType == "string":
		return "text"
	default:
		return "a mapping of settings"
	}
}
