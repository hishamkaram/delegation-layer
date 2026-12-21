package inventoryfixture

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type inventoryReadEntry struct {
	mode os.FileMode
	data string
	link string
}

func (f *Fixture[R]) Snapshot(t *testing.T) map[string]inventoryReadEntry {
	t.Helper()
	tree := map[string]inventoryReadEntry{}
	err := filepath.WalkDir(f.store.Root, func(path string, _ os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, statErr := os.Lstat(path)
		if statErr != nil {
			return statErr
		}
		entry := inventoryReadEntry{mode: info.Mode()}
		var readErr error
		if info.Mode().IsRegular() {
			var data []byte
			data, readErr = os.ReadFile(path)
			entry.data = string(data)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			entry.link, readErr = os.Readlink(path)
		}
		if readErr != nil {
			return readErr
		}
		tree[path] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func (f *Fixture[R]) RequireUnchanged(t *testing.T, before map[string]inventoryReadEntry) {
	t.Helper()
	if after := f.Snapshot(t); !reflect.DeepEqual(before, after) {
		t.Fatal("inventory validation changed tree bytes/modes or repaired state")
	}
}
