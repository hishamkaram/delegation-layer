package upgradefixture

import (
	"os"
	"path/filepath"
	"testing"
)

func RetargetExecutable(t *testing.T) string {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(directory, "corrected-delegate")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nexit 64\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return executable
}
