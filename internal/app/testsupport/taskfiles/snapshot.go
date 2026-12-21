package taskfiles

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func Snapshot(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || !entry.Type().IsRegular() || strings.HasSuffix(path, ".lock") {
			return walkErr
		}
		data, readErr := os.ReadFile(path)
		files[path] = data
		return readErr
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// RequireUnchanged fails when any pre-existing file changed or
// disappeared. A fix may add its own handoff records; it may not rewrite them.
func RequireUnchanged(t *testing.T, before map[string][]byte) {
	t.Helper()
	for path, want := range before {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("existing task record changed: %s err=%v", path, err)
		}
	}
}
