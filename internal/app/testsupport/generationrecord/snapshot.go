package generationrecord

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
)

func Snapshot(t *testing.T, root string) map[string][]byte {
	t.Helper()
	base := filepath.Join(root, ".supervisor")
	paths := []string{
		filepath.Join(base, "supervisor.identity.json"),
		filepath.Join(base, "daemon.identity.json"),
	}
	snapshot := make(map[string][]byte, len(paths))
	for _, path := range paths {
		snapshot[path] = testfile.Read(t, path)
	}
	return snapshot
}

func RequireUnchanged(t *testing.T, snapshot map[string][]byte) {
	t.Helper()
	for path, want := range snapshot {
		if got := testfile.Read(t, path); !bytes.Equal(got, want) {
			t.Fatalf("published generation file changed: path=%s got=%q want=%q", path, got, want)
		}
	}
}
