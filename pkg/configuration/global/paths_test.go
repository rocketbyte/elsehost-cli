package global

import (
	"os"
	"path/filepath"
	"testing"
)

// TestConfigurationPathIn checks which global configuration file is used.
func TestConfigurationPathIn(t *testing.T) {
	home := t.TempDir()
	current, legacy := filepath.Join(home, ".elsehost.yml"), filepath.Join(home, ".offload.yml")
	if path := configurationPathIn(home); path != current {
		t.Errorf("no file: got %s, expected %s", path, current)
	}
	if err := os.WriteFile(legacy, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if path := configurationPathIn(home); path != legacy {
		t.Errorf("legacy only: got %s, expected %s", path, legacy)
	}
	if err := os.WriteFile(current, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if path := configurationPathIn(home); path != current {
		t.Errorf("both: got %s, expected %s", path, current)
	}
}
