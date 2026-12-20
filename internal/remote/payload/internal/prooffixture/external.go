package prooffixture

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// NativeFault recognizes an untyped native refusal raised outside the
// journal by its message.
func NativeFault(message string) func(error) bool {
	return func(err error) bool { return err != nil && strings.Contains(err.Error(), message) }
}

// NotPrivate is the refusal of a directory whose mode is not private.
func NotPrivate(err error) bool { return NativeFault("must be private")(err) }

// AssertExternalFault runs attempt while the reference journal's
// proofs fail, which must give the uncertainty and the external fault, and
// then with healthy proofs, which must give the external fault alone.
func AssertExternalFault(t *testing.T, store *taskdir.Store, id string, external func(error) bool, attempt func() error) {
	t.Helper()
	fault := &Barrier{target: filepath.Join(store.Root, "remote-refs", id), armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if err := attempt(); !errors.Is(err, prooferr.ErrUncertainDurability) || !external(err) || fault.refused == 0 {
		t.Fatalf("external fault over a failed proof = %v after %d refused proofs; want the uncertainty and the external fault", err, fault.refused)
	}
	fault.Disarm()
	if err := attempt(); errors.Is(err, prooferr.ErrUncertainDurability) || !external(err) {
		t.Fatalf("external fault over a healthy proof = %v; want the external fault alone", err)
	}
}
