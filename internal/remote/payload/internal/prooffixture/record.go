package prooffixture

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func ArmReference(t *testing.T, store *taskdir.Store, id string) *Barrier {
	t.Helper()
	fault := &Barrier{target: filepath.Join(store.Root, "remote-refs", id), armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	return fault
}
