package operationfiles

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// OperationDirectory is the fixture path of one workspace operation journal.
func OperationDirectory(store *taskdir.Store, operationID string) string {
	return filepath.Join(store.Root, "workspace-operations", operationID)
}

// WriteOperationFile replaces one named file of an operation journal outside
// the journal's own writers, to model corruption.
func WriteOperationFile(t *testing.T, store *taskdir.Store, operationID, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(OperationDirectory(store, operationID), name), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// RemoveOperationFile removes one named file of an operation journal.
func RemoveOperationFile(t *testing.T, store *taskdir.Store, operationID, name string) {
	t.Helper()
	if err := os.Remove(filepath.Join(OperationDirectory(store, operationID), name)); err != nil {
		t.Fatal(err)
	}
}

// MakeBareOperationDirectory creates an operation directory with no records,
// as left by a crash before its request was published.
func MakeBareOperationDirectory(t *testing.T, store *taskdir.Store, operationID string) {
	t.Helper()
	if err := os.Mkdir(OperationDirectory(store, operationID), 0o700); err != nil {
		t.Fatal(err)
	}
}
