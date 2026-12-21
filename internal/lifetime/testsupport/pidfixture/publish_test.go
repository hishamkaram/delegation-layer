//go:build linux || darwin

package pidfixture

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPIDPublicationRefusesOccupiedStage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "child.pid")
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, path+".tmp"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("10\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Publish(path, 123); !errors.Is(err, os.ErrExist) {
		t.Errorf("collision returned %v", err)
	}
	requireContent(t, other, "untouched")
	requireContent(t, path, "10\n")
	if target, err := os.Readlink(path + ".tmp"); err != nil || target != other {
		t.Fatalf("displaced link=%q err=%v", target, err)
	}
	if err := os.Remove(path + ".tmp"); err != nil {
		t.Fatal(err)
	}
	if err := Publish(path, 123); err != nil {
		t.Fatal(err)
	}
	requireContent(t, path, "123\n")
	if pid := Wait(t, path); pid != 123 {
		t.Fatalf("reader observed PID=%d", pid)
	}
}

func requireContent(t *testing.T, path, expected string) {
	t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != expected {
		t.Errorf("%s=%q err=%v, want %q", path, data, err, expected)
	}
}
