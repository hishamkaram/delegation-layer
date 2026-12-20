package inspectiontasks

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func RequireNone(t *testing.T, store *taskdir.Store) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(store.Root, "tasks"))
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("inspection path created ordinary task records: %v", entries)
	}
}
