package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func CanonicalPath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// CanonicalTempDir creates an owned directory below the native temporary
// parent. The short prefix keeps supervisor endpoints under it within the
// platform socket-path limit.
func CanonicalTempDir(t *testing.T) string {
	t.Helper()
	directory, err := os.MkdirTemp("", "dla-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cleanupErr := os.RemoveAll(directory); cleanupErr != nil {
			t.Error(cleanupErr)
		}
	})
	return CanonicalPath(t, directory)
}
