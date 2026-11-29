// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package stack

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

// TestEnvironmentArgs adds the chosen environment's arguments when the
// command runs, and runs it as it is in other environments.
func TestEnvironmentArgs(t *testing.T) {
	m, err := manifest.Parse([]byte(`version: 1
environments: [development, test, production]
services:
  dev:
    image: node:22
    processes:
      api:
        command: echo run
        environments:
          development: --configuration=development
          test: --configuration=test --verbose
      web: echo web
`))
	if err != nil {
		t.Fatal(err)
	}
	api := m.Services.Get("dev").Processes[0]
	command := WithEnvironmentArgs(api.Command, api.Environments)
	for environment, want := range map[string]string{
		"development": "run --configuration=development",
		"test":        "run --configuration=test --verbose",
		"production":  "run",
		"":            "run",
	} {
		run := exec.Command("sh", "-c", command)
		run.Env = []string{"OFFLOAD_ENVIRONMENT=" + environment}
		out, err := run.Output()
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Errorf("%q: %q, %v", environment, out, err)
		}
	}
	if WithEnvironmentArgs("echo web", nil) != "echo web" {
		t.Error("commands without environments should stay as they are")
	}

	// The long form survives a round trip.
	out, err := manifest.Marshal(m, manifest.MarshalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	again, err := manifest.Parse(out)
	if err != nil || len(again.Services.Get("dev").Processes[0].Environments) != 2 {
		t.Fatalf("round trip: %v\n%s", err, out)
	}

	resolved, err := Resolve(m, Selection{Environment: "production"})
	if err != nil {
		t.Fatal(err)
	}
	if unsupported := resolved.Unsupported(m); len(unsupported) != 1 || unsupported[0] != "api" {
		t.Errorf("unsupported %v", unsupported)
	}
}

func TestEnvironmentArgsValidation(t *testing.T) {
	for _, bad := range []string{
		"          staging: --configuration=staging\n",   // not declared
		"          test: --configuration='test'\n",       // quotes
		"          test: --configuration=test; rm -rf\n", // shell
	} {
		_, err := manifest.Parse([]byte("version: 1\nenvironments: [development, test]\nservices:\n  dev:\n    image: node:22\n    processes:\n" +
			"      api:\n        command: node api\n        environments:\n" + bad))
		if manifest.Problems(err) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
