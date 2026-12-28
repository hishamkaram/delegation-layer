package socketfixture

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestShortRootRejectsReplacementAndRetainsUnresolvedWork(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(parent, alias); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"replace", "retain", "close"} {
		t.Run(action, func(t *testing.T) {
			checkShortRoot(t, alias, parent, action)
		})
	}
}

func TestAcquireIgnoresTemporaryDirectoryOverride(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "unusable"))
	root, err := Acquire("test-")
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Finish(true); err != nil {
		t.Fatal(err)
	}
}

func checkShortRoot(t *testing.T, alias, parent, action string) {
	t.Helper()
	root, err := AcquireAt(alias, "test-")
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	t.Cleanup(func() {
		if !closed {
			if closeErr := root.Finish(false); closeErr != nil {
				t.Error(closeErr)
			}
		}
	})
	path := root.Path()
	if filepath.Dir(path) != parent {
		t.Fatalf("got %q outside canonical fixture parent %q", path, parent)
	}
	if action == "replace" {
		replaceShortRoot(t, path)
	}
	marker := filepath.Join(path, "marker")
	if err := os.WriteFile(marker, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	finishErr := root.Finish(action != "retain")
	closed = true
	if (finishErr != nil) != (action == "replace") {
		t.Fatalf("finish %s: %v", action, finishErr)
	}
	if action == "close" {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("closed fixture was not removed: %v", err)
		}
	} else if data, err := os.ReadFile(marker); err != nil || string(data) != "keep" {
		t.Fatalf("modified protected contents: %q, %v", data, err)
	}
}

func replaceShortRoot(t *testing.T, path string) {
	t.Helper()
	if err := os.Rename(path, path+"-original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
}
