// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// fsys reads files inside a project directory. All paths are relative POSIX
// paths. Reads are bounded in size, and paths that resolve outside the project
// (through ".." or symbolic links) are treated as missing.
type fsys struct {
	// root is the absolute project directory with symbolic links resolved.
	root string
}

// newFS creates a reader for directory, which must be an absolute path to an
// existing directory.
func newFS(directory string) (*fsys, error) {
	if !filepath.IsAbs(directory) {
		return nil, errors.New("project directory must be an absolute path")
	}
	root, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return nil, fmt.Errorf("unable to resolve project directory: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("unable to read project directory: %w", err)
	} else if !info.IsDir() {
		return nil, errors.New("project path is not a directory")
	}
	return &fsys{root: root}, nil
}

// resolve converts a relative POSIX path into an absolute path inside the
// project, or reports false if it escapes the project.
func (f *fsys) resolve(relative string) (string, bool) {
	clean := path.Clean("/" + strings.ReplaceAll(relative, "\\", "/"))
	full := filepath.Join(f.root, filepath.FromSlash(clean))
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", false
	}
	if resolved != f.root && !strings.HasPrefix(resolved, f.root+string(filepath.Separator)) {
		return "", false
	}
	return resolved, true
}

// isFile indicates whether a regular file exists at the path.
func (f *fsys) isFile(relative string) bool {
	full, ok := f.resolve(relative)
	if !ok {
		return false
	}
	info, err := os.Stat(full)
	return err == nil && info.Mode().IsRegular()
}

// isDir indicates whether a directory exists at the path.
func (f *fsys) isDir(relative string) bool {
	full, ok := f.resolve(relative)
	if !ok {
		return false
	}
	info, err := os.Stat(full)
	return err == nil && info.IsDir()
}

// read returns the content of a regular file, up to maxFileSize bytes.
func (f *fsys) read(relative string) ([]byte, bool) {
	full, ok := f.resolve(relative)
	if !ok {
		return nil, false
	}
	file, err := os.Open(full)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(file, maxFileSize))
	if err != nil {
		return nil, false
	}
	return data, true
}

// readString returns a file's content as a string, or "" if it's unreadable.
func (f *fsys) readString(relative string) string {
	data, _ := f.read(relative)
	return string(data)
}

// subdirs lists the visible subdirectories of a directory, sorted, skipping
// dependency, build, and cache folders.
func (f *fsys) subdirs(relative string) []string {
	full, ok := f.resolve(relative)
	if !ok {
		return nil
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		return nil
	}
	var dirs []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || skippedDirs[name] {
			continue
		}
		child := join(relative, name)
		if f.isDir(child) {
			dirs = append(dirs, child)
		}
	}
	sort.Strings(dirs)
	return dirs
}

// files lists the regular files directly inside a directory, sorted.
func (f *fsys) files(relative string) []string {
	full, ok := f.resolve(relative)
	if !ok {
		return nil
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if child := join(relative, entry.Name()); f.isFile(child) {
			names = append(names, child)
		}
	}
	sort.Strings(names)
	return names
}

// glob expands a workspace pattern such as "apps/*", "packages/**", or
// "tools/cli" into matching directories. Only "*" and "**" path segments are
// supported, which covers the patterns workspace tools use in practice.
func (f *fsys) glob(pattern string) []string {
	pattern = strings.TrimPrefix(strings.TrimSuffix(path.Clean(strings.ReplaceAll(pattern, "\\", "/")), "/"), "./")
	if pattern == "" || pattern == "." || strings.HasPrefix(pattern, "..") || strings.HasPrefix(pattern, "/") {
		return nil
	}
	segments := strings.Split(pattern, "/")
	var results []string
	var walk func(dir string, rest []string, depth int)
	walk = func(dir string, rest []string, depth int) {
		if depth > maxScanDepth {
			return
		}
		if len(rest) == 0 {
			if dir != "." && f.isDir(dir) {
				results = append(results, dir)
			}
			return
		}
		segment := rest[0]
		switch {
		case segment == "**":
			// Match zero or more directory levels.
			walk(dir, rest[1:], depth)
			for _, child := range f.subdirs(dir) {
				walk(child, rest, depth+1)
			}
		case strings.Contains(segment, "*"):
			for _, child := range f.subdirs(dir) {
				if matched, _ := path.Match(segment, path.Base(child)); matched {
					walk(child, rest[1:], depth+1)
				}
			}
		default:
			walk(join(dir, segment), rest[1:], depth+1)
		}
	}
	walk(".", segments, 0)
	sort.Strings(results)
	return dedupe(results)
}

// join joins relative POSIX paths, treating "." as the root.
func join(base, name string) string {
	if base == "." || base == "" {
		return path.Clean(name)
	}
	return path.Join(base, name)
}

// dedupe removes adjacent duplicates from a sorted slice.
func dedupe(items []string) []string {
	var out []string
	for i, item := range items {
		if i == 0 || item != items[i-1] {
			out = append(out, item)
		}
	}
	return out
}
