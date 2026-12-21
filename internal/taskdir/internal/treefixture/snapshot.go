package treefixture

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

type record struct {
	mode os.FileMode
	data string
	link string
}

// Snapshot captures modes, exact regular file bytes and link targets without following links.
func Snapshot(t *testing.T, root string) map[string]record {
	t.Helper()
	tree := map[string]record{}
	testassert.Must(t, filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		item := record{mode: info.Mode()}
		if info.Mode().IsRegular() {
			var data []byte
			data, err = os.ReadFile(path)
			item.data = string(data)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			item.link, err = os.Readlink(path)
		}
		if err != nil {
			return err
		}
		tree[path] = item
		return nil
	}))
	return tree
}
