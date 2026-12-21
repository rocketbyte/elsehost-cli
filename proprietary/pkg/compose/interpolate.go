// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package compose

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
)

// LookupFunc resolves a variable name to its value, indicating whether or not
// the variable is set.
type LookupFunc func(name string) (string, bool)

// interpolate expands variable references in value using the Compose
// interpolation rules. It supports $VAR, ${VAR}, ${VAR:-default},
// ${VAR-default}, ${VAR:?error}, ${VAR?error}, ${VAR:+replacement},
// ${VAR+replacement}, and $$ as an escaped dollar sign. Default and
// replacement values are themselves interpolated.
func interpolate(value string, lookup LookupFunc) (string, error) {
	var result strings.Builder
	for i := 0; i < len(value); i++ {
		// Copy anything that isn't the start of a reference.
		if value[i] != '$' {
			result.WriteByte(value[i])
			continue
		}

		// A trailing dollar sign is treated literally.
		if i+1 == len(value) {
			result.WriteByte('$')
			continue
		}

		// Handle escaped dollar signs.
		if value[i+1] == '$' {
			result.WriteByte('$')
			i++
			continue
		}

		// Handle the braced form.
		if value[i+1] == '{' {
			end := matchingBrace(value, i+1)
			if end < 0 {
				return "", fmt.Errorf("unterminated variable reference in %q", value)
			}
			expanded, err := expandBraced(value[i+2:end], lookup)
			if err != nil {
				return "", err
			}
			result.WriteString(expanded)
			i = end
			continue
		}

		// Handle the unbraced form, which consists of a name made of letters,
		// digits, and underscores that doesn't start with a digit.
		j := i + 1
		for j < len(value) && isNameByte(value[j], j == i+1) {
			j++
		}
		if j == i+1 {
			// Not a valid name, so treat the dollar sign literally.
			result.WriteByte('$')
			continue
		}
		if resolved, ok := lookup(value[i+1 : j]); ok {
			result.WriteString(resolved)
		}
		i = j - 1
	}
	return result.String(), nil
}

// matchingBrace returns the index of the brace that closes the one at open,
// accounting for nested references in default values, or -1 if there is none.
func matchingBrace(value string, open int) int {
	depth := 0
	for i := open; i < len(value); i++ {
		switch value[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// isNameByte indicates whether or not b may appear in a variable name. Digits
// are not permitted as the first character.
func isNameByte(b byte, first bool) bool {
	switch {
	case b == '_', b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z':
		return true
	case b >= '0' && b <= '9':
		return !first
	default:
		return false
	}
}

// expandBraced expands the contents of a ${...} reference.
func expandBraced(body string, lookup LookupFunc) (string, error) {
	// Split the name from any modifier.
	nameEnd := 0
	for nameEnd < len(body) && isNameByte(body[nameEnd], nameEnd == 0) {
		nameEnd++
	}
	if nameEnd == 0 {
		return "", fmt.Errorf("invalid variable reference ${%s}", body)
	}
	name, modifier := body[:nameEnd], body[nameEnd:]
	resolved, set := lookup(name)

	// Handle the plain form.
	if modifier == "" {
		return resolved, nil
	}

	// Determine the operator. A colon prefix means that an empty value is
	// treated the same as an unset one.
	treatEmptyAsUnset := strings.HasPrefix(modifier, ":")
	if treatEmptyAsUnset {
		modifier = modifier[1:]
	}
	if modifier == "" {
		return "", fmt.Errorf("invalid variable reference ${%s}", body)
	}
	operator, argument := modifier[0], modifier[1:]
	present := set && !(treatEmptyAsUnset && resolved == "")

	switch operator {
	case '-':
		if present {
			return resolved, nil
		}
		return interpolate(argument, lookup)
	case '+':
		if present {
			return interpolate(argument, lookup)
		}
		return "", nil
	case '?':
		if present {
			return resolved, nil
		}
		message, err := interpolate(argument, lookup)
		if err != nil {
			return "", err
		}
		if message == "" {
			message = "required variable is missing a value"
		}
		return "", fmt.Errorf("%s: %s", name, message)
	default:
		return "", fmt.Errorf("invalid variable reference ${%s}", body)
	}
}

// loadDotEnv reads KEY=VALUE pairs from a .env file. A missing file is not an
// error. Blank lines and lines starting with # are ignored, an optional
// "export " prefix is accepted, and values wrapped in matching single or
// double quotes have those quotes removed.
func loadDotEnv(path string) (map[string]string, error) {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("unable to open environment file: %w", err)
	}
	defer file.Close()

	values := make(map[string]string)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') ||
				(value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		values[key] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("unable to read environment file: %w", err)
	}
	return values, nil
}

// environmentLookup returns a lookup function that consults the process
// environment first and the provided .env values second, matching the
// precedence that Docker Compose uses.
func environmentLookup(dotEnv map[string]string) LookupFunc {
	return func(name string) (string, bool) {
		if value, ok := os.LookupEnv(name); ok {
			return value, true
		}
		value, ok := dotEnv[name]
		return value, ok
	}
}
