package priorhandoff

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/interruption"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/lifetimefixture"
)

// lifetimeProofFault counts and fails the barrier that proves one task's
// lifetime records.
type lifetimeProofFault struct {
	faultfixture.BaseFaultInjector
	directory string
	fail      bool
	proofs    int
}

func (f *lifetimeProofFault) OnDirBarrier(path string) error {
	if path != f.directory {
		return nil
	}
	f.proofs++
	if f.fail {
		return errors.New("injected lifetime directory barrier failure")
	}
	return nil
}

// A runner can publish between the initial inspection and the lifetime
// proof. The final publication check must cover the newly visible outcome.
func TestSuccessorRefusalProvesPublicationAfterClosure(t *testing.T) {
	store, td, _ := testsupport.NewAppTestTask(t, true)
	lifetimefixture.RecordRecoverableLifetime(t, td, lifetimefixture.ClosureOrderBoot)
	lifetimefixture.CloseRunnerLifetime(t, td)
	if _, cleanup, err := td.Collect(predicateref.FixturePredicateRef()); errors.Join(cleanup, err) != nil {
		t.Fatal(errors.Join(cleanup, err))
	}
	fault := &lifetimeProofFault{directory: td.Dir, fail: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if _, interrupted, err := interruption.ClosureInterruption(t.Context(), td); err != nil || interrupted || fault.proofs != 0 {
		t.Fatalf("passive eligibility = %v, %v with %d proofs", interrupted, err, fault.proofs)
	}
	interrupted, err := provenClosureInterruption(t.Context(), td)
	if interrupted || !errors.Is(err, prooferr.ErrUncertainDurability) || fault.proofs != 1 {
		t.Fatalf("unproven publication = %v, %v with %d proofs", interrupted, err, fault.proofs)
	}
	fault.fail, fault.proofs = false, 0
	interrupted, err = provenClosureInterruption(t.Context(), td)
	if err != nil || interrupted || fault.proofs != 1 {
		t.Fatalf("published retry = %v, %v with %d proofs", interrupted, err, fault.proofs)
	}
}

// A continuation admits a successor on its predecessor's closure-proven
// interruption, so the closure is proven durable before the interruption is
// reported: a failed barrier is uncertain durability and no interruption, and
// a retry repeats the proof. The passive rule that status and continuation
// offers use reads the same closure with no barrier.
func TestSuccessorAdmissionProvesThePredecessorClosure(t *testing.T) {
	store, td, _ := testsupport.NewAppTestTask(t, false)
	lifetimefixture.RecordRecoverableLifetime(t, td, lifetimefixture.ClosureOrderBoot)
	lifetimefixture.CloseRunnerLifetime(t, td)
	fault := &lifetimeProofFault{directory: filepath.Join(td.Dir, "lifetime"), fail: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })

	if _, interrupted, err := interruption.ClosureInterruption(t.Context(), td); err != nil || !interrupted || fault.proofs != 0 {
		t.Fatalf("reported interruption = %t, %v with %d proofs; want it reported with no proof", interrupted, err, fault.proofs)
	}
	interrupted, err := provenClosureInterruption(t.Context(), td)
	if interrupted || !errors.Is(err, prooferr.ErrUncertainDurability) || fault.proofs != 1 {
		t.Fatalf("interruption over an unproven closure = %t, %v with %d proofs; want uncertain durability from the one proof", interrupted, err, fault.proofs)
	}
	fault.fail, fault.proofs = false, 0
	interrupted, err = provenClosureInterruption(t.Context(), td)
	if err != nil || !interrupted || fault.proofs != 1 {
		t.Fatalf("interruption retry = %t, %v with %d proofs; want it proven by the repeated proof", interrupted, err, fault.proofs)
	}
}
