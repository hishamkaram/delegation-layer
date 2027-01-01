package installationupgrade

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/policy"
)

// resumeKeepingTasks continues a saved change for a start that keeps tasks.
func resumeKeepingTasks(t *testing.T, phase activation.Phase, saved policy.Tasks) (plan, error) {
	t.Helper()
	interrupted(t, phase)
	var resumed plan
	err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
		o := operation{lease: l}
		if err := o.load(l.Snapshot().Change); err != nil {
			return err
		}
		o.plan.Policy = saved
		if err := o.save(phase); err != nil {
			return err
		}
		o = operation{lease: l, request: Request{KeepTasks: true}}
		err := o.loadOrPrepare(t.Context())
		resumed = o.plan
		return err
	})
	return resumed, err
}

func TestAStartThatKeepsTasksChangesOnlyACancellingOffer(t *testing.T) {
	for saved, want := range map[policy.Tasks]policy.Tasks{policy.Cancel: policy.Wait, policy.Wait: policy.Wait, policy.Manual: policy.Manual, policy.Ask: policy.Ask} {
		// The fixture offers a release that is gone, so the offer itself cannot go on.
		got, err := resumeKeepingTasks(t, activation.Offered, saved)
		if !errors.Is(err, os.ErrNotExist) || got.Policy != want || got.Confirm != (want == policy.Ask) {
			t.Errorf("offer with %q: %q, confirm %v, %v", saved, got.Policy, got.Confirm, err)
		}
	}
}

func TestAStartThatKeepsTasksDoesNotContinueACancellation(t *testing.T) {
	_, err := resumeKeepingTasks(t, activation.Preparing, policy.Cancel)
	if !errors.Is(err, activation.ErrConflict) || !slices.Contains(diagnostic.Codes(err), diagnostic.Policy) {
		t.Errorf("a started cancellation went on: %v", err)
	}
}
