package preparedbytes

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func Read(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	records := make(map[string][]byte)
	for _, name := range []string{"task.json", "meta.json", "brief.md"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		records[name] = data
	}
	return records
}

func RequireUnchanged(t *testing.T, dir string, predecessor map[string][]byte) {
	t.Helper()
	for name, want := range predecessor {
		got, readErr := os.ReadFile(filepath.Join(dir, name))
		if readErr != nil || !bytes.Equal(got, want) {
			t.Fatalf("predecessor %s changed: err=%v", name, readErr)
		}
	}
}
