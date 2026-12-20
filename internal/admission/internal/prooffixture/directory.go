package prooffixture

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// directoryProofFault fails directory proofs after the first allow proofs
// have passed: every later one, or only the next fail when fail is positive.
// It counts each proof it sees.
type DirectoryFault struct {
	faultfixture.BaseFaultInjector
	Allow  int
	Fail   int
	Proofs int
}

func (f *DirectoryFault) OnDirBarrier(string) error {
	f.Proofs++
	if f.Proofs <= f.Allow || (f.Fail > 0 && f.Proofs > f.Allow+f.Fail) {
		return nil
	}
	return errors.New("injected directory barrier failure")
}

func (f *DirectoryFault) OnPostLinkDirBarrier(string) error {
	return f.OnDirBarrier("")
}

// failProofs installs a fault that fails every proof after allow have passed
// and returns the function that clears it.
func FailProofs(t *testing.T, store *taskdir.Store, allow int) (clear func()) {
	t.Helper()
	store.SetFaultInjector(&DirectoryFault{Allow: allow})
	clear = func() { store.SetFaultInjector(nil) }
	t.Cleanup(clear)
	return clear
}

// proofsOf counts the directory proofs one passing call issues.
func ProofsOf(t *testing.T, store *taskdir.Store, call func() error) int {
	t.Helper()
	counter := &DirectoryFault{Allow: 1 << 30}
	store.SetFaultInjector(counter)
	defer store.SetFaultInjector(nil)
	if err := call(); err != nil {
		t.Fatalf("calibration call: %v", err)
	}
	return counter.Proofs
}

func RequireUncertainOnly(t *testing.T, err error) {
	t.Helper()
	causeassert.Require(t, "unproven record", err, prooferr.ErrUncertainDurability)
	causeassert.Reject(t, "unproven record", err, task.ErrEvidenceFault)
}
