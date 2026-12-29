package synchronization

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rocketbyte/elsehost-cli/pkg/filesystem"
)

// TestRemoveEndpointData tests that removeEndpointData removes the data of the
// specified session only.
func TestRemoveEndpointData(t *testing.T) {
	// Use a separate data directory.
	t.Setenv("MUTAGEN_DATA_DIRECTORY", t.TempDir())
	caches, err := filesystem.Mutagen(true, filesystem.MutagenSynchronizationCachesDirectoryName)
	if err != nil {
		t.Fatal("unable to create caches directory:", err)
	}
	staging, err := filesystem.Mutagen(true, filesystem.MutagenSynchronizationStagingDirectoryName)
	if err != nil {
		t.Fatal("unable to create staging directory:", err)
	}

	// Create data for two sessions.
	paths := func(session string) []string {
		return []string{
			filepath.Join(caches, session+"_alpha"), filepath.Join(caches, session+"_beta"),
			filepath.Join(staging, session+"-alpha", "00"), filepath.Join(staging, session+"-beta", "00"),
		}
	}
	for _, path := range append(paths("ended"), paths("other")...) {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal("unable to create directory:", err)
		} else if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
			t.Fatal("unable to create file:", err)
		}
	}

	// Remove one session's data and verify the result.
	removeEndpointData("ended")
	for _, path := range paths("ended") {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Error("data still exists:", path)
		}
	}
	for _, path := range paths("other") {
		if _, err := os.Stat(path); err != nil {
			t.Error("another session's data was removed:", path)
		}
	}
}
