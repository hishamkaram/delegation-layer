package testfiles

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

type entrySnapshot struct {
	mode  os.FileMode
	size  int64
	mtime int64
	link  string
}

// Snapshot records every entry below root without following symlinks.
func Snapshot(t *testing.T, root string) map[string]entrySnapshot {
	t.Helper()
	snap := map[string]entrySnapshot{}
	testassert.Must(t, filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		entry := entrySnapshot{mode: info.Mode(), size: info.Size(), mtime: info.ModTime().UnixNano()}
		if info.Mode()&os.ModeSymlink != 0 {
			if entry.link, err = os.Readlink(path); err != nil {
				return err
			}
		}
		snap[path] = entry
		return nil
	}))
	return snap
}
