package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestConfigurationFileName checks which project file is found.
func TestConfigurationFileName(t *testing.T) {
	cases := []struct {
		files    []string
		expected string
		fails    bool
	}{
		{nil, "elsehost.yaml", false},
		{[]string{"elsehost.yml"}, "elsehost.yml", false},
		{[]string{"elsehost.yaml"}, "elsehost.yaml", false},
		{[]string{"offload.yml"}, "offload.yml", false},
		{[]string{"offload.yaml"}, "offload.yaml", false},
		{[]string{"elsehost.yml", "elsehost.yaml"}, "elsehost.yaml", false},
		{[]string{"offload.yml", "offload.yaml"}, "offload.yml", false},
		{[]string{"elsehost.yml", "offload.yml"}, "", true},
		{[]string{"elsehost.yaml", "offload.yaml"}, "", true},
	}
	for _, c := range cases {
		directory := t.TempDir()
		for _, name := range c.files {
			if err := os.WriteFile(filepath.Join(directory, name), []byte("version: 1\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		name, err := ConfigurationFileName(directory)
		if c.fails {
			if err == nil || !strings.Contains(err.Error(), "both") {
				t.Errorf("%v: expected an error naming both files, got %q, %v", c.files, name, err)
			}
			continue
		}
		if err != nil || name != c.expected {
			t.Errorf("%v: got %q, %v; expected %q", c.files, name, err, c.expected)
		}
	}
}

// TestConfigurationFileNameIgnoresFolders checks that a folder named like a
// project file isn't taken for one.
func TestConfigurationFileNameIgnoresFolders(t *testing.T) {
	directory := t.TempDir()
	if err := os.Mkdir(filepath.Join(directory, "elsehost.yml"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "offload.yml"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if name, err := ConfigurationFileName(directory); err != nil || name != "offload.yml" {
		t.Errorf("got %q, %v; expected offload.yml", name, err)
	}
}
