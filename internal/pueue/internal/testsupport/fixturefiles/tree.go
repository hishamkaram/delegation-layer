package fixturefiles

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type File struct {
	Mode     fs.FileMode
	Modified time.Time
	Contents string
}

func Tree(t *testing.T, root string) map[string]File {
	t.Helper()
	files := make(map[string]File)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return infoErr
		}
		file := File{Mode: info.Mode(), Modified: info.ModTime()}
		if info.Mode().IsRegular() && info.Mode().Perm()&0o111 == 0 {
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			file.Contents = string(data)
		}
		files[path] = file
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func AssertAfterProbe(t *testing.T, root string, before map[string]File) {
	t.Helper()
	if !maps.Equal(before, Tree(t, root)) {
		t.Fatal("warm probe changed root entries, bytes, modes, or modification times")
	}
}

func AssertAfterUpgrade(t *testing.T, root string, before map[string]File) {
	t.Helper()
	if !reflect.DeepEqual(before, Tree(t, root)) {
		t.Fatal("refused upgrade changed durable state")
	}
}
