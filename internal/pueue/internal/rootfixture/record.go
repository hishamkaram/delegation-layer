package rootfixture

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
)

func WriteState(t *testing.T, stateRoot string) {
	t.Helper()
	Directory(t, stateRoot)
	rootID, err := randomid.NewRootID()
	if err != nil {
		t.Fatal(err)
	}
	rootData, err := controlrecord.MarshalCanonical(rootrecord.RootRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        rootID,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateRoot, "root.json"), rootData, 0o600); err != nil {
		t.Fatal(err)
	}
}

func Directory(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
}
