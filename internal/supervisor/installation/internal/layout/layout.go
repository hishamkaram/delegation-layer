package layout

import (
	"errors"
	"os"
	"path/filepath"
)

const managedRunnerName = "delegate-run"

func BundledSupervisorPairHasEntry(directory string) bool {
	for _, name := range []string{"pueue", "pueued"} {
		if _, err := os.Lstat(filepath.Join(directory, name)); err == nil || !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

// SelectBundledSupervisorDirectory owns bundle layout selection for runtime
// resolution and passive metadata observation. Any colocated entry wins.
func SelectBundledSupervisorDirectory(directory string, explicit bool) string {
	if explicit || BundledSupervisorPairHasEntry(directory) {
		return directory
	}
	libexec := filepath.Clean(filepath.Join(directory, "..", "libexec"))
	if BundledSupervisorPairHasEntry(libexec) {
		return libexec
	}
	return directory
}

func BundledSupervisorDirectory(initialSupervisorExecutable string) (string, error) {
	if initialSupervisorExecutable != "" {
		return filepath.Dir(initialSupervisorExecutable), nil
	}
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	self = CanonicalExecutablePath(self)
	return filepath.Dir(self), nil
}

func CanonicalExecutablePath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

func ManagedRunnerFromExecutable(self string) string {
	return filepath.Join(filepath.Dir(CanonicalExecutablePath(self)), managedRunnerName)
}
