package gitfixture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func Directory(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}

const (
	BaseOID = "1111111111111111111111111111111111111111"
	HeadOID = "2222222222222222222222222222222222222222"
	TreeOID = "3333333333333333333333333333333333333333"
	BlobOID = "4444444444444444444444444444444444444444"
)

func Inventory(paths ...string) []byte {
	var output strings.Builder
	for _, path := range paths {
		output.WriteString("worktree " + path + "\x00HEAD " + BaseOID + "\x00locked native reason\nwith newline\x00\x00")
	}
	return []byte(output.String())
}

func ParentAlias(t *testing.T, target string) string {
	t.Helper()
	parent := filepath.Join(Directory(t), "parent-alias")
	if err := os.Symlink(filepath.Dir(target), parent); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(parent, filepath.Base(target))
}
