package socketfixture

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAcquireUsesCanonicalHome(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(home, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", alias)
	root, err := Acquire("test-")
	if err != nil {
		t.Fatal(err)
	}
	path := root.Path()
	if err := root.Finish(true); err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != home {
		t.Fatalf("got %q outside canonical home %q", path, home)
	}
}
