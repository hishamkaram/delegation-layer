package testsupport

import (
	"os"
	"path/filepath"
	"testing"
)

func Bundle(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	for _, name := range []string{"delegate", "delegate-run", "pueue", "pueued"} {
		// If accidentally executed, this fixture creates a visible sentinel.
		contents := "#!/bin/sh\ntouch '" + filepath.Join(directory, "launched") + "'\nexit 99\n"
		if err := os.WriteFile(filepath.Join(directory, name), []byte(contents), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(directory, "delegate")
}
