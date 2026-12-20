package remotedata

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
)

func TestLayoutPathsAndClassifier(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "state")
	rid, id := strings.Repeat("a", 32), strings.Repeat("b", 32)
	for _, tc := range []struct {
		layout   taskremote.RemoteDataLayout
		family   Family
		relative string
		role     Role
	}{{0, Inputs, filepath.Join(".state.remote-inputs", rid, id), Destination}, {2, Inputs, filepath.Join(".state.remote-data", rid, id, "inputs"), Destination}, {2, Snapshot, filepath.Join(".state.remote-data", rid, id, "snapshot"), Origin}, {2, Outputs, filepath.Join(".state.remote-data", rid, id, "outputs"), Destination}} {
		path, err := Path(tc.layout, state, rid, id, tc.family)
		if err != nil || path != filepath.Join(base, tc.relative) {
			t.Fatalf("path=%q %v", path, err)
		}
		loc, managed, err := Classify(filepath.Join(path, "workspace", "nested"))
		if err != nil || !managed || loc.Root != state || loc.RootID != rid || loc.TaskID != id || loc.Layout != tc.layout || loc.Family != tc.family || loc.Role != tc.role {
			t.Fatalf("classify=%+v %v %v", loc, managed, err)
		}
	}
	for _, path := range []string{base, filepath.Join(base, ".state.remote-data", "bad", "bad", "inputs"), "relative"} {
		if _, yes, e := Classify(path); e != nil || yes {
			t.Fatalf("unmanaged path %q: %v %v", path, yes, e)
		}
	}
}

func TestOpenRejectsSymlinkAndNonprivateDirectory(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "state")
	rid, id := strings.Repeat("a", 32), strings.Repeat("b", 32)
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(base, ".state.remote-data")); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(2, state, rid, id, Inputs, true); err == nil {
		t.Fatal("symlink accepted")
	}
	if err := os.Remove(filepath.Join(base, ".state.remote-data")); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(base, ".state.remote-data")
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	// A restrictive umask must not make this deliberately shared fixture private.
	if err := os.Chmod(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(2, state, rid, id, Inputs, true); err == nil {
		t.Fatal("nonprivate accepted")
	}
}
