// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package manifest

import (
	"strings"
	"testing"
)

func TestUseCompose(t *testing.T) {
	content := "# My project.\nversion: 1\n\nhooks:\n  before_start: [./seed.sh] # seed data\n\n# The services.\nservices:\n  web: {image: x, ports: [\"3000\"]}\n"
	updated, err := UseCompose([]byte(content), "compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(updated)
	for _, want := range []string{"# My project.", "# seed data", "compose: compose.yaml", "# The services."} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	m, err := Parse(updated)
	if err != nil {
		t.Fatalf("result isn't valid: %v\n%s", err, text)
	}
	if m.Compose != "compose.yaml" || len(m.Services) != 0 || len(m.Hooks.BeforeStart) != 1 {
		t.Errorf("result = %+v", m)
	}
	if _, err := UseCompose(updated, "compose.yaml"); err == nil {
		t.Error("ejected twice")
	}
}
