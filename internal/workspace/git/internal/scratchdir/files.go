package scratchdir

import (
	"errors"
	"fmt"
	"os"
)

// Files retains the original private names for cleanup. A caller may pass a
// copy of the paths to Git without gaining authority to change the cleanup set.
type Files struct{ paths Paths }

// Names returns the private index paths for the current capture.
func (f Files) Names() Paths { return f.paths }

func (f Files) Close() error { return removeScratchFiles(f.paths.all()) }

// Paths names a single capture's private files. Observed is the read-only
// copy of the real index that every index observation reads; Index is the
// separate private index that capture mutates.
type Paths struct {
	Index    string
	Skip     string
	Preserve string
	Rules    string
	Overlay  string
	Observed string
}

func Prepare(directory string) (Files, error) {
	prefixes := []string{"delegate-index-", "delegate-skip-", "delegate-preserve-", "delegate-rules-", "delegate-overlay-", "delegate-observed-index-"}
	paths := make([]string, len(prefixes))
	for index, prefix := range prefixes {
		path, err := temporaryPath(directory, prefix)
		if err != nil {
			return Files{}, errors.Join(err, removeScratchFiles(paths[:index]))
		}
		paths[index] = path
	}
	return Files{paths: Paths{Index: paths[0], Skip: paths[1], Preserve: paths[2], Rules: paths[3], Overlay: paths[4], Observed: paths[5]}}, nil
}

func (s Paths) all() []string {
	return []string{s.Index, s.Skip, s.Preserve, s.Rules, s.Overlay, s.Observed}
}

func temporaryPath(directory, pattern string) (string, error) {
	file, err := os.CreateTemp(directory, pattern)
	if err != nil {
		return "", fmt.Errorf("create Git capture scratch file: %w", err)
	}
	path := file.Name()
	if err = file.Close(); err != nil {
		removeErr := os.Remove(path)
		return "", errors.Join(fmt.Errorf("close Git capture scratch file: %w", err), removeErr)
	}
	if err = os.Remove(path); err != nil {
		return "", fmt.Errorf("prepare Git capture scratch path: %w", err)
	}
	return path, nil
}

func removeScratchFiles(paths []string) error {
	var joined error
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			joined = errors.Join(joined, fmt.Errorf("remove Git capture scratch file %s: %w", path, err))
		}
	}
	return joined
}
