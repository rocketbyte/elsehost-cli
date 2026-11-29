// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package stack

import (
	"reflect"
	"strings"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

const selectionManifest = `version: 1
environments: [development, production]
services:
  dev:
    image: node:22
    processes:
      api: pnpm api
      web: pnpm web
      worker: pnpm worker
    depends_on: [db]
  admin:
    image: node:22
    script: pnpm admin
  db:
    image: postgres:17
  cache:
    image: redis:7
`

func TestResolve(t *testing.T) {
	m, err := manifest.Parse([]byte(selectionManifest))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name      string
		selection Selection
		start     []string
		stop      []string
		processes map[string][]string
		env       string
		all       bool
	}{
		{"everything", Selection{}, []string{"dev", "admin", "db", "cache"}, nil, map[string][]string{}, "development", true},
		{"processes", Selection{Only: []string{"worker", "api"}, Environment: "production"},
			[]string{"dev", "db"}, []string{"admin", "cache"}, map[string][]string{"dev": {"api", "worker"}}, "production", false},
		{"whole sandbox", Selection{Only: []string{"dev", "api"}}, []string{"dev", "db"}, []string{"admin", "cache"}, map[string][]string{}, "development", false},
		{"every process", Selection{Only: []string{"api", "web", "worker", "admin", "db", "cache"}}, []string{"dev", "admin", "db", "cache"}, nil, map[string][]string{}, "development", true},
		{"service", Selection{Only: []string{"cache"}}, []string{"cache"}, []string{"dev", "admin", "db"}, map[string][]string{}, "development", false},
	} {
		resolved, err := Resolve(m, test.selection)
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		if !reflect.DeepEqual(resolved.Start, test.start) || !reflect.DeepEqual(resolved.Stop, test.stop) ||
			!reflect.DeepEqual(resolved.Processes, test.processes) || resolved.Environment != test.env || resolved.All != test.all {
			t.Errorf("%s: %+v", test.name, resolved)
		}
	}

	resolved, _ := Resolve(m, Selection{Only: []string{"api"}, Environment: "production"})
	if got, want := resolved.Variables("dev", "db"), []string{"OFFLOAD_ENVIRONMENT=production", "OFFLOAD_SELECTED_DEV='api'"}; !reflect.DeepEqual(got, want) {
		t.Errorf("variables %v, want %v", got, want)
	}
	for _, selection := range []Selection{{Only: []string{"nope"}}, {Environment: "staging"}} {
		if _, err := Resolve(m, selection); err == nil {
			t.Errorf("%+v was accepted", selection)
		}
	}
}

func TestComposeReadsSelection(t *testing.T) {
	m, _ := manifest.Parse([]byte(selectionManifest))
	files, err := Build(m, Options{ProjectName: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	compose := string(files.Compose)
	for _, want := range []string{"OFFLOAD_ENVIRONMENT: ${OFFLOAD_ENVIRONMENT:-development}", "OFFLOAD_SELECTED: ${OFFLOAD_SELECTED_DEV:-}"} {
		if !strings.Contains(compose, want) {
			t.Errorf("compose lacks %q:\n%s", want, compose)
		}
	}
}
