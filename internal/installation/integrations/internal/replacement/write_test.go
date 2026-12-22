package replacement_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/installation/integrations/internal/replacement"
)

func TestRevokedReceiptRestoresExistingDocumentAndStaysAbsent(t *testing.T) {
	root := t.TempDir()
	var changes []replacement.File
	for _, name := range []string{"SKILL.md", "receipt.json"} {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
		var before unix.Stat_t
		if err := unix.Lstat(path, &before); err != nil {
			t.Fatal(err)
		}
		changes = append(changes, replacement.File{Path: path, Before: before, Data: []byte("replacement")})
	}
	if err := os.Remove(changes[1].Path); err != nil {
		t.Fatal(err)
	}
	err := replacement.Apply(t.Context(), changes)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("want revoked receipt, got %v", err)
	}
	got, err := os.ReadFile(changes[0].Path)
	if err != nil || string(got) != "original" {
		t.Fatalf("original document lost: %q %v", got, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "SKILL.md" {
		t.Fatalf("revoked receipt or staged files left behind: %v %v", entries, err)
	}
}
