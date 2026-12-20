package fixturefiles

import (
	"bytes"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pathstate"
)

func readEvidence(t *testing.T, path string) ([]byte, error) {
	t.Helper()
	if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o111 != 0 {
		t.Fatalf("executable contents are not fixture evidence: %s", path)
	}
	return os.ReadFile(path)
}

func Read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := readEvidence(t, path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func Snapshot(t *testing.T, path string) ([]byte, bool) {
	t.Helper()
	data, err := readEvidence(t, path)
	if pathstate.OnlyMissing(err) {
		return nil, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return data, true
}

func AssertUnchanged(t *testing.T, path string, want []byte, wantPresent bool) {
	t.Helper()
	got, gotPresent := Snapshot(t, path)
	if gotPresent != wantPresent || !bytes.Equal(got, want) {
		t.Fatalf("private test artifact %s changed", path)
	}
}

func SnapshotAll(t *testing.T, paths []string) map[string][]byte {
	t.Helper()
	files := make(map[string][]byte, len(paths))
	for _, path := range paths {
		data, found := Snapshot(t, path)
		if found {
			files[path] = data
		}
	}
	return files
}

func AssertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("mode %s = %#o, want %#o", path, got, want)
	}
}
