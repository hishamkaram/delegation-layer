package generationfixture

import (
	"errors"
	"path/filepath"
	"testing"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func NewGenerationStore(t *testing.T) *taskdir.Store {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := taskdir.InitStore(filepath.Join(base, "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store
}

func WriteGenerationGroup(t *testing.T, store *taskdir.Store, request grouprecord.GroupRequestRecord) {
	t.Helper()
	control, err := store.OpenInspectionGroup(true)
	if err != nil {
		t.Fatal(err)
	}
	created, writeErr := control.Put("request.json", request)
	if err := errors.Join(writeErr, control.Close()); err != nil || !created {
		t.Fatalf("create group fixture: created=%t err=%v", created, err)
	}
}
