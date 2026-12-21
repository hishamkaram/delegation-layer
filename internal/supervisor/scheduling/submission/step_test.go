package submission_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/submission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// The native fault that fails the gate's proof also fails later barriers of
// the submit path, so an uncertain submission alone does not show which step
// refused. Here the gate's own answer is recorded on the staged entry that
// production dispatch uses: the submission stops at the gate, with the gate's
// error, before a queue row is added, the receipt committed or the permit
// consumed, and the retry passes through a gate that proved.
func TestSubmissionStopsAtTheGateThatCannotProve(t *testing.T) {
	f := newProvenGateFixture(t)
	real := upgradeRealGateFixture{owner: f.owner, client: f.client, adds: f.adds}
	permit, td, launch := prepareRealGateUpgradeSubmission(t, real)
	production := submission.SubmissionGate(f.owner.Store.Root)
	var answers []error
	gate := func(ctx context.Context, binding supervisorref.SupervisorRef) (pueue.SubmissionAuthorization, error) {
		authorization, err := production(ctx, binding)
		answers = append(answers, err)
		return authorization, err
	}

	commits := 0
	commit := func(queueobservation.Observation) error {
		commits++
		return nil
	}
	restore := generationfixture.FailPrivateSupervisorBarrier(t, f.base)
	_, err := f.client.SubmitStagedWithGate(t.Context(), permit, launch, gate, commit)
	if len(answers) != 1 || !errors.Is(answers[0], prooferr.ErrUncertainDurability) {
		t.Fatalf("gate answers over an unprovable authority = %v, want one uncertain durability", answers)
	}
	if !errors.Is(err, answers[0]) || f.adds.Load() != 0 || commits != 0 || permit.IsConsumed() {
		t.Fatalf("submission did not stop at its gate: adds=%d commits=%d consumed=%t err=%v", f.adds.Load(), commits, permit.IsConsumed(), err)
	}
	if _, readErr := td.ReadSubmission(); !task.RecordAbsent(readErr) {
		t.Fatalf("submission record after a failed gate = %v, want absent", readErr)
	}

	restore()
	answers = nil
	if _, err = f.client.SubmitStagedWithGate(t.Context(), permit, launch, gate, commit); err != nil || f.adds.Load() != 1 || commits != 1 {
		t.Fatalf("submission after the proof succeeds: adds=%d commits=%d err=%v", f.adds.Load(), commits, err)
	}
	if len(answers) != 1 || answers[0] != nil {
		t.Fatalf("gate answers after the proof succeeds = %v, want one acceptance", answers)
	}
}
