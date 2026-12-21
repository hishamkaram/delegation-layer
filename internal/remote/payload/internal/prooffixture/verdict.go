package prooffixture

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// AssertReferenceVerdict runs attempt over a failing proof of the
// reference journal, which must give uncertainty without verdict, and then
// over a proven one, which must give verdict.
func AssertReferenceVerdict(t *testing.T, store *taskdir.Store, id string, verdict error, attempt func() error) {
	t.Helper()
	AssertVerdict(t, store, filepath.Join(store.Root, "remote-refs", id), verdict, attempt)
}

// AssertVerdict is AssertReferenceVerdict over the
// journal directory target.
func AssertVerdict(t *testing.T, store *taskdir.Store, target string, verdict error, attempt func() error) {
	t.Helper()
	fault := &Barrier{target: target, armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if err := attempt(); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, verdict) || fault.refused == 0 {
		t.Fatalf("attempt over an unproven read = %v after %d refused proofs; want uncertainty without %v", err, fault.refused, verdict)
	}
	fault.Disarm()
	if err := attempt(); !errors.Is(err, verdict) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("attempt over a proven read = %v; want %v", err, verdict)
	}
}
