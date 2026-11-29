// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package stack

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

// TestFindRegistryLogins passes only the logins for the registries that the
// project names.
func TestFindRegistryLogins(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(project, ".npmrc"), []byte("@acme:registry=https://pkgs.example.com/acme/npm/registry/\nalways-auth=true\n"), 0o644)
	user := filepath.Join(home, ".npmrc")
	t.Setenv("ACME_TOKEN", "from-env")
	os.WriteFile(user, []byte(strings.Join([]string{
		"//pkgs.example.com/acme/npm/registry/:username=acme",
		"//pkgs.example.com/acme/npm/registry/:_password=${ACME_TOKEN}",
		"//pkgs.example.com/acme/npm/:email=dev@example.com",
		"//pkgs.example.com/acme/npm/registry/:cafile=/etc/ca.pem",
		"//registry.npmjs.org/:_authToken=public-secret",
		"//other.example.com/:_authToken=other-secret",
	}, "\n")), 0o600)

	logins, err := FindRegistryLogins(project, user)
	if err != nil || logins == nil {
		t.Fatal(logins, err)
	}
	want := "//pkgs.example.com/acme/npm/registry/:username=acme\n" +
		"//pkgs.example.com/acme/npm/registry/:_password=from-env\n" +
		"//pkgs.example.com/acme/npm/:email=dev@example.com\n"
	if logins.Content != want {
		t.Errorf("content:\n%s", logins.Content)
	}
	if !reflect.DeepEqual(logins.Hosts, []string{"pkgs.example.com"}) {
		t.Errorf("hosts %v", logins.Hosts)
	}

	// Projects without registries of their own get nothing.
	os.WriteFile(filepath.Join(project, ".npmrc"), []byte("save-exact=true\n"), 0o644)
	if logins, _ := FindRegistryLogins(project, user); logins != nil {
		t.Errorf("unexpected logins %+v", logins)
	}
}

// TestRegistryLoginsInCompose mounts the logins for installs only.
func TestRegistryLoginsInCompose(t *testing.T) {
	m, err := manifest.Parse([]byte("version: 1\nservices:\n  web:\n    image: node:22\n    install: pnpm install\n    script: pnpm dev\n  db:\n    image: postgres:17\n"))
	if err != nil {
		t.Fatal(err)
	}
	files, err := Build(m, Options{ProjectName: "acme", RegistryLogins: true})
	if err != nil {
		t.Fatal(err)
	}
	compose := string(files.Compose)
	if strings.Count(compose, "${HOME}/.offload-credentials/acme/npmrc:/run/offload/npmrc:ro") != 1 ||
		!strings.Contains(compose, "OFFLOAD_REGISTRY_CONFIG: /run/offload/npmrc") {
		t.Errorf("compose:\n%s", compose)
	}
}

func TestPortOwners(t *testing.T) {
	m, err := manifest.Parse([]byte("version: 1\nservices:\n  dev:\n    image: node:22\n    processes:\n" +
		"      api: export PORT=3001 && node api\n      web: vite --port=4200\n      job: node job\n    ports: [\"3001\", \"4200\", \"9229\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	dev := m.Services.Get("dev")
	if owners := PortOwners(dev); !reflect.DeepEqual(owners, map[uint16]string{3001: "api", 4200: "web"}) {
		t.Errorf("owners %v", owners)
	}
	resolved, err := Resolve(m, Selection{Only: []string{"api"}})
	if err != nil {
		t.Fatal(err)
	}
	if !resolved.Runs(dev, 3001) || resolved.Runs(dev, 4200) || !resolved.Runs(dev, 9229) {
		t.Error("only the chosen app's ports, and unknown ones, should run")
	}
}
