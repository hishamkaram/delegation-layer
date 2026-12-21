package installationfixture

import (
	"os"
	"path/filepath"
	"testing"
)

func SelectionExecutable(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture, never executed or read"), 0o700); err != nil {
		t.Fatal(err)
	}
}
