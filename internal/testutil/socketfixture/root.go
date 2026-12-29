package socketfixture

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
)

// Parent resolves the native directory that holds short fixture roots. Each
// platform selects one whose path leaves room for Unix socket names.
func Parent() (string, error) {
	directory, err := shortDirectory()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(directory)
}

// Acquire transfers a pinned short root to the owner of the listener or
// command. Call Finish with true only after all users of the path have closed.
func Acquire(prefix string) (*fixturepath.Directory, error) {
	parent, err := Parent()
	if err != nil {
		return nil, err
	}
	return AcquireAt(parent, prefix)
}

// AcquireAt is Acquire below a parent that the caller owns.
func AcquireAt(parent, prefix string) (*fixturepath.Directory, error) {
	root, err := fixturepath.TemporaryAt(parent, prefix)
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
