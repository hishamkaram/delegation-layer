package installationfixture

import (
	"os"
	"path/filepath"
	"testing"
)

func InstalledRunner(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "delegate-run")
	// Metadata-only fixture; it is never executed or read by the host.
	if err := os.WriteFile(path, []byte("fixture"), 0o100); err != nil {
		t.Fatal(err)
	}
	return path
}

func ChangeInstalledRunner(t *testing.T, path, change string) string {
	t.Helper()
	if change == "missing" {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		return "installation_missing"
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(filepath.Dir(path), "replacement")
	if err = os.WriteFile(replacement, []byte("fixture"), info.Mode()); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(replacement, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	return "installation_changed"
}
