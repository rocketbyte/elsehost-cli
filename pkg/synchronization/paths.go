package synchronization

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/rocketbyte/elsehost-cli/pkg/filesystem"
)

// pathForSession computes the path to the serialized session for the given
// session identifier. An empty session identifier will return the sessions
// directory path.
func pathForSession(sessionIdentifier string) (string, error) {
	// Compute/create the sessions directory.
	sessionsDirectoryPath, err := filesystem.Mutagen(true, filesystem.MutagenSynchronizationSessionsDirectoryName)
	if err != nil {
		return "", fmt.Errorf("unable to compute/create sessions directory: %w", err)
	}

	// Success.
	return filepath.Join(sessionsDirectoryPath, sessionIdentifier), nil
}

// pathForArchive computes the path to the serialized archive for the given
// session identifier.
func pathForArchive(session string) (string, error) {
	// Compute/create the archives directory.
	archivesDirectoryPath, err := filesystem.Mutagen(true, filesystem.MutagenSynchronizationArchivesDirectoryName)
	if err != nil {
		return "", fmt.Errorf("unable to compute/create archives directory: %w", err)
	}

	// Success.
	return filepath.Join(archivesDirectoryPath, session), nil
}

// removeEndpointData removes the cache and staging root that local endpoints
// keep in the data directory for a terminated session. The names need to be
// kept in sync with those in the local endpoint package. Failures are ignored,
// because housekeeping removes whatever is left once it's old enough.
func removeEndpointData(session string) {
	caches, cachesErr := filesystem.Mutagen(false, filesystem.MutagenSynchronizationCachesDirectoryName)
	staging, stagingErr := filesystem.Mutagen(false, filesystem.MutagenSynchronizationStagingDirectoryName)
	for _, endpoint := range []string{"alpha", "beta"} {
		if cachesErr == nil {
			os.Remove(filepath.Join(caches, session+"_"+endpoint))
		}
		if stagingErr == nil {
			os.RemoveAll(filepath.Join(staging, session+"-"+endpoint))
		}
	}
}
