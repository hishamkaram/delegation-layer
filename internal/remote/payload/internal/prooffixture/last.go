package prooffixture

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

// AssertLastReadMismatch counts the journal's barriers in an
// unfaulted attempt that refuses a mismatch, then refuses only the last of
// them. Every earlier proof, the caller's included, passes, so the refused
// barrier is the one that covers the record read after the caller's proof:
// the attempt must report that uncertainty without the mismatch, and the
// mismatch once the fault is cleared.
func AssertLastReadMismatch(t *testing.T, store *taskdir.Store, journal string, attempt func() error) {
	t.Helper()
	fault := &FinalBarrier{target: journal}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	err := attempt()
	causeassert.Require(t, "unfaulted attempt", err, taskfault.ErrIdentityMismatch)
	if fault.barriers < 2 {
		t.Fatalf("unfaulted attempt = %v with %d barriers; want the mismatch after the caller's proof and the read's", err, fault.barriers)
	}
	fault.ArmLast()
	err = attempt()
	causeassert.Reject(t, "unproven record read", err, taskfault.ErrIdentityMismatch)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.refused != 1 {
		t.Fatalf("attempt over an unproven record read = %v after %d refused proofs; want uncertainty without the mismatch", err, fault.refused)
	}
	fault.Disarm()
	err = attempt()
	causeassert.Require(t, "proven record read", err, taskfault.ErrIdentityMismatch)
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("attempt over a proven record read = %v; want identity mismatch", err)
	}
}
