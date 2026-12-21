// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package compose

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// mapLookup creates a lookup function backed by a map.
func mapLookup(values map[string]string) LookupFunc {
	return func(name string) (string, bool) {
		value, ok := values[name]
		return value, ok
	}
}

func TestInterpolate(t *testing.T) {
	lookup := mapLookup(map[string]string{"PORT": "8080", "EMPTY": ""})
	tests := []struct {
		input    string
		expected string
		fails    bool
	}{
		{"3000:3000", "3000:3000", false},
		{"$PORT:80", "8080:80", false},
		{"${PORT}:80", "8080:80", false},
		{"${MISSING:-3000}:80", "3000:80", false},
		{"${EMPTY:-3000}:80", "3000:80", false},
		{"${EMPTY-3000}:80", ":80", false},
		{"${PORT:+9000}", "9000", false},
		{"${MISSING:+9000}", "", false},
		{"${MISSING:-${PORT}}", "8080", false},
		{"$$PORT", "$PORT", false},
		{"cost: $5", "cost: $5", false},
		{"${MISSING:?set it}", "", true},
		{"${PORT", "", true},
		{"${}", "", true},
	}
	for _, test := range tests {
		result, err := interpolate(test.input, lookup)
		if test.fails {
			if err == nil {
				t.Errorf("interpolating %q: expected failure, got %q", test.input, result)
			}
			continue
		}
		if err != nil {
			t.Errorf("interpolating %q: unexpected error: %v", test.input, err)
		} else if result != test.expected {
			t.Errorf("interpolating %q: got %q, expected %q", test.input, result, test.expected)
		}
	}
}

func TestParseShortPortSyntax(t *testing.T) {
	tests := []struct {
		input    string
		expected []PortMapping
		fails    bool
	}{
		{"3000", []PortMapping{{Target: 3000, Protocol: "tcp"}}, false},
		{"8080:80", []PortMapping{{Published: 8080, Target: 80, Protocol: "tcp"}}, false},
		{"127.0.0.1:3000:3000", []PortMapping{{HostIP: "127.0.0.1", Published: 3000, Target: 3000, Protocol: "tcp"}}, false},
		{"127.0.0.1::5000", []PortMapping{{HostIP: "127.0.0.1", Target: 5000, Protocol: "tcp"}}, false},
		{"[::1]:6000:6000", []PortMapping{{HostIP: "::1", Published: 6000, Target: 6000, Protocol: "tcp"}}, false},
		{"5353:53/udp", []PortMapping{{Published: 5353, Target: 53, Protocol: "udp"}}, false},
		{"9000-9001:9000-9001", []PortMapping{
			{Published: 9000, Target: 9000, Protocol: "tcp"},
			{Published: 9001, Target: 9001, Protocol: "tcp"},
		}, false},
		{"9000-9005:80", []PortMapping{{Target: 80, Protocol: "tcp"}}, false},
		{"9000-9001:80-82", nil, true},
		{"0:80", nil, true},
		{"70000:80", nil, true},
		{"a:b:c:d", nil, true},
		{"1-200:1-200", nil, true},
	}
	for _, test := range tests {
		result, err := parseShortPortSyntax(test.input)
		if test.fails {
			if err == nil {
				t.Errorf("parsing %q: expected failure, got %v", test.input, result)
			}
			continue
		}
		if err != nil {
			t.Errorf("parsing %q: unexpected error: %v", test.input, err)
		} else if diff := cmp.Diff(test.expected, result); diff != "" {
			t.Errorf("parsing %q: mismatch (-expected +actual):\n%s", test.input, diff)
		}
	}
}

func TestParseShortVolumeSyntax(t *testing.T) {
	tests := []struct {
		input    string
		expected Mount
	}{
		{"./:/app", Mount{Type: MountTypeBind, Source: "./", Target: "/app"}},
		{".:/app:cached", Mount{Type: MountTypeBind, Source: ".", Target: "/app"}},
		{"/data:/data:ro", Mount{Type: MountTypeBind, Source: "/data", Target: "/data"}},
		{"~/cache:/cache", Mount{Type: MountTypeBind, Source: "~/cache", Target: "/cache"}},
		{`C:\project:/app`, Mount{Type: MountTypeBind, Source: `C:\project`, Target: "/app"}},
		{"node_modules:/app/node_modules", Mount{Type: MountTypeVolume, Source: "node_modules", Target: "/app/node_modules"}},
		{"/app/tmp", Mount{Type: MountTypeVolume, Target: "/app/tmp"}},
	}
	for _, test := range tests {
		result, err := parseShortVolumeSyntax(test.input)
		if err != nil {
			t.Errorf("parsing %q: unexpected error: %v", test.input, err)
		} else if diff := cmp.Diff(test.expected, result); diff != "" {
			t.Errorf("parsing %q: mismatch (-expected +actual):\n%s", test.input, diff)
		}
	}
}

func TestParse(t *testing.T) {
	data := []byte(`
services:
  web:
    image: node:22-alpine
    ports:
      - "127.0.0.1:${WEB_PORT:-3000}:3000"
      - 9229
    volumes:
      - ./:/app
      - node_modules:/app/node_modules
      - type: tmpfs
        target: /tmp
  db:
    image: postgres:17
    ports:
      - target: 5432
        published: "15432"
        host_ip: 127.0.0.1
    volumes:
      - type: volume
        source: pgdata
        target: /var/lib/postgresql/data
volumes:
  node_modules:
  pgdata:
`)
	project, err := Parse(data, mapLookup(nil))
	if err != nil {
		t.Fatal("unable to parse:", err)
	}
	expected := &Project{Services: []Service{
		{
			Name:  "db",
			Ports: []PortMapping{{HostIP: "127.0.0.1", Published: 15432, Target: 5432, Protocol: "tcp"}},
			Mounts: []Mount{
				{Type: MountTypeVolume, Source: "pgdata", Target: "/var/lib/postgresql/data"},
			},
		},
		{
			Name: "web",
			Ports: []PortMapping{
				{HostIP: "127.0.0.1", Published: 3000, Target: 3000, Protocol: "tcp"},
				{Target: 9229, Protocol: "tcp"},
			},
			Mounts: []Mount{
				{Type: MountTypeBind, Source: "./", Target: "/app"},
				{Type: MountTypeVolume, Source: "node_modules", Target: "/app/node_modules"},
			},
		},
	}}
	if diff := cmp.Diff(expected, project); diff != "" {
		t.Errorf("project mismatch (-expected +actual):\n%s", diff)
	}
}

func TestFindAndLoadWithDotEnv(t *testing.T) {
	directory := t.TempDir()

	if _, err := Find(directory); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound for empty directory, got %v", err)
	}

	// Both files exist; compose.yaml takes precedence.
	for _, name := range []string{"docker-compose.yml", "compose.yaml"} {
		content := "services:\n  web:\n    ports: [\"${WEB_PORT}:80\"]\n"
		if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(directory, ".env"), []byte("# comment\nexport WEB_PORT=\"4100\"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	name, err := Find(directory)
	if err != nil {
		t.Fatal("unable to find Compose file:", err)
	} else if name != "compose.yaml" {
		t.Errorf("found %q, expected compose.yaml", name)
	}

	project, err := Load(filepath.Join(directory, name))
	if err != nil {
		t.Fatal("unable to load:", err)
	}
	if got := project.Services[0].Ports[0].Published; got != 4100 {
		t.Errorf("published port is %d, expected 4100 from .env", got)
	}
}
