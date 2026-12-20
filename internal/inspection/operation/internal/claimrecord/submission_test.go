package claimrecord_test

import (
	"errors"
	"testing"
	"time"

	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// submissionProofFault counts directory proofs and fails them while failing
// is set.
type submissionProofFault struct {
	faultfixture.BaseFaultInjector
	failing bool
	proofs  int
}

func (f *submissionProofFault) OnDirBarrier(string) error {
	f.proofs++
	if f.failing {
		return errors.New("injected directory barrier failure")
	}
	return nil
}

func (f *submissionProofFault) OnPostLinkDirBarrier(string) error {
	return f.OnDirBarrier("")
}

// The submission guard reader answers from the guard alone: an absent guard
// is unclaimed with no proof issued, a present guard is claimed once proven,
// and a present guard whose proof fails is uncertain, never a claim.
func TestSubmissionClaimedReadsTheProvenGuard(t *testing.T) {
	store, request, binding := opfixture.New(t)
	created := time.Now().UTC()
	op, err := opjournal.OpenOperation(store, request, binding, created)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	fault := &submissionProofFault{}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })

	if claimed, claimErr := op.SubmissionClaimedContext(t.Context()); claimed || claimErr != nil || fault.proofs != 0 {
		t.Fatalf("absent guard = %t, %v with %d proofs; want unclaimed and no proof", claimed, claimErr, fault.proofs)
	}
	if _, err = op.ClaimSubmissionContext(t.Context(), created.Add(time.Millisecond)); err != nil {
		t.Fatal(err)
	}

	fault.failing = true
	if claimed, claimErr := op.SubmissionClaimedContext(t.Context()); claimed || !errors.Is(claimErr, prooferr.ErrUncertainDurability) || errors.Is(claimErr, task.ErrEvidenceFault) {
		t.Fatalf("present guard over a failed proof = %t, %v; want unclaimed and uncertain durability", claimed, claimErr)
	}
	fault.failing = false
	fault.proofs = 0
	if claimed, claimErr := op.SubmissionClaimedContext(t.Context()); !claimed || claimErr != nil || fault.proofs == 0 {
		t.Fatalf("present guard = %t, %v with %d proofs; want a proven claim", claimed, claimErr, fault.proofs)
	}
}
