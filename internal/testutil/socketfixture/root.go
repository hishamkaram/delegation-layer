package socketfixture

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
)

// Home resolves the native home directory before creation. Fixtures needing
// short socket paths use this parent and keep cleanup with their resource owner.
func Home() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(home)
}

// Acquire transfers a pinned short root to the owner of the listener or
// command. Call Finish with true only after all users of the path have closed.
func Acquire(prefix string) (*fixturepath.Directory, error) {
	home, err := Home()
	if err != nil {
		return nil, err
	}
	root, err := fixturepath.TemporaryAt(home, prefix)
	if err != nil {
		return nil, errors.Join(err, root.Finish(true))
	}
	return root, nil
}

func TempRoot(t *testing.T) string {
	t.Helper()
	directory, err := Acquire("di-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if removeErr := directory.Finish(true); removeErr != nil {
			t.Error(removeErr)
		}
	})
	return directory.Path()
}
