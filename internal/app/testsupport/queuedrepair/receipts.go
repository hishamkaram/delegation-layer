package queuedrepair

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
)

func Directory(root string) string {
	return filepath.Join(root, "runner-repair")
}

func ReceiptNames(t *testing.T, directory string) []string {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "r-") && strings.HasSuffix(entry.Name(), ".json") {
			names = append(names, entry.Name())
		}
	}
	return names
}

// RemoveSole removes the sole published repair receipt and
// returns its name.
func RemoveSole(t *testing.T, directory string) string {
	t.Helper()
	names := ReceiptNames(t, directory)
	if len(names) != 1 {
		t.Fatalf("repair receipts = %q, want exactly one", names)
	}
	if err := os.Remove(filepath.Join(directory, names[0])); err != nil {
		t.Fatal(err)
	}
	return names[0]
}

func Snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	directory := Directory(root)
	if _, err := os.Stat(directory); errors.Is(err, os.ErrNotExist) {
		return map[string]string{}
	} else if err != nil {
		t.Fatal(err)
	}
	result := make(map[string]string)
	for _, name := range ReceiptNames(t, directory) {
		result[name] = string(testfile.Read(t, filepath.Join(directory, name)))
	}
	return result
}
