package testsupport

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func Materialize(t *testing.T, appDir string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "legacy")
	source := os.DirFS(filepath.Join(appDir, "testdata", "scheduler-v1", "state"))
	err := fs.WalkDir(source, ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		target := filepath.Join(root, filepath.FromSlash(name))
		if entry.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		data, err := fs.ReadFile(source, name)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return root
}
