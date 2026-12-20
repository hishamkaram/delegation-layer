package profilefixture

import (
	"os"
	"path/filepath"
	"testing"
)

// fixtureClaudeEnvironment installs a fixture claude executable on PATH.
func Environment(t *testing.T) string {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, "claude"), []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", directory)
	t.Setenv("PATH", directory)
	return directory
}
