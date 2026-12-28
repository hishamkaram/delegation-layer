package socketfixture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParentStaysOutsideHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := Parent()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(home, parent)
	if err != nil {
		t.Fatal(err)
	}
	if relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		t.Fatalf("Finder can write into fixture parent %q inside home %q", parent, home)
	}
}
