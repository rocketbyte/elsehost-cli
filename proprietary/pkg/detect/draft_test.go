// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"strings"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
)

func TestDraftMarksGuesses(t *testing.T) {
	root := writeTree(t, map[string]string{
		"package.json": `{"scripts":{"start":"node server.js"},"dependencies":{"express":"4.0.0"}}`,
	})
	draft := mustRun(t, root).Draft(DraftOptions{})
	data, err := draft.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "    ports: # TODO(offload): port 3000 is a guess") {
		t.Errorf("guessed port isn't marked:\n%s", text)
	}
	if !strings.HasPrefix(text, "# Offload project manifest") || !strings.Contains(text, "This file is yours") {
		t.Errorf("header is missing:\n%s", text)
	}
	if lines := draft.GuessList(); len(lines) != 1 || !strings.HasPrefix(lines[0], "services.my-project.ports: ") {
		t.Errorf("guesses = %v", lines)
	}
	if _, err := manifest.Parse(data); err != nil {
		t.Errorf("draft isn't valid: %v", err)
	}
}

func TestDraftForComposeProject(t *testing.T) {
	root := writeTree(t, map[string]string{
		"compose.yaml": "services:\n  web:\n    image: nginx\n",
		"package.json": `{"scripts":{"dev":"vite"},"devDependencies":{"vite":"6"}}`,
	})
	draft := mustRun(t, root).Draft(DraftOptions{})
	if draft.Manifest.Compose != "compose.yaml" || len(draft.Manifest.Services) != 0 || draft.Empty {
		t.Errorf("draft = %+v", draft.Manifest)
	}
	roundTrip(t, draft)
}

func TestDraftForUnknownProject(t *testing.T) {
	draft := mustRun(t, writeTree(t, map[string]string{"README.md": "hi"})).Draft(DraftOptions{})
	if !draft.Empty {
		t.Fatal("empty project not reported")
	}
	data, err := draft.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "# TODO(offload): Offload couldn't detect") || !strings.Contains(string(data), "\nversion: 1\n") {
		t.Errorf("empty draft:\n%s", data)
	}
	// The example must be a valid manifest once uncommented.
	var example strings.Builder
	example.WriteString("version: 1\n")
	inExample := false
	for _, line := range strings.Split(string(data), "\n") {
		if line == "# services:" {
			inExample = true
		}
		if inExample && strings.HasPrefix(line, "# Or run") {
			break
		}
		if inExample {
			example.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "#"), " ") + "\n")
		}
	}
	if _, err := manifest.Parse([]byte(example.String())); err != nil {
		t.Errorf("the commented example isn't valid: %v\n%s", err, example.String())
	}
}
