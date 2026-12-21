package testsupport

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
)

func CanonicalPath(t *testing.T, path string) string {
	t.Helper()
	canonical, err := config.CanonicalizePath(path)
	if err != nil {
		t.Fatal(err)
	}
	return canonical
}

func WriteGitConfig(t *testing.T, directory, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(directory, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, ".git", "config"), []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}
