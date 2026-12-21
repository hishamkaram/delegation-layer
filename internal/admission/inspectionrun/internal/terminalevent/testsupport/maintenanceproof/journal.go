package maintenanceproof

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type Snapshot struct {
	Requested     uint64 `json:"requested"`
	Attempted     uint64 `json:"attempted"`
	Completed     uint64 `json:"completed"`
	FullRequested uint64 `json:"full_requested"`
	FullCompleted uint64 `json:"full_completed"`
}

func Read(t *testing.T, root string) Snapshot {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, ".supervisor", "queue-maintenance.json"))
	if err != nil {
		t.Fatal(err)
	}
	var journal Snapshot
	if err := json.Unmarshal(data, &journal); err != nil {
		t.Fatal(err)
	}
	return journal
}

func RequireSettled(t *testing.T, root string) {
	t.Helper()
	journal := Read(t, root)
	if journal.Requested == 0 || journal.Attempted != journal.Requested || journal.Completed != journal.Requested || journal.FullRequested != journal.FullCompleted {
		t.Errorf("recovery consumed its wake without settling: %+v", journal)
	}
}
