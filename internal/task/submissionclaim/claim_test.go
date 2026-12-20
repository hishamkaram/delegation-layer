package submissionclaim

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type claimCleanupError struct{ error }

func (e *claimCleanupError) Unwrap() error { return e.error }

func (e *claimCleanupError) AsCleanup(target any) bool {
	dst, ok := target.(**claimCleanupError)
	if ok {
		*dst = e
	}
	return ok
}

func TestCleanSubmissionLoss(t *testing.T) {
	lost := fmt.Errorf("claim: %w", task.ErrAlreadySubmitted)
	if !CleanLoss(lost, errors.Join(lost, nil)) {
		t.Fatal("clean refusal did not permit recovery")
	}
	for _, err := range []error{
		nil,
		errors.Join(lost, context.Canceled),
		errors.Join(lost, task.ErrStageCleanup),
		errors.Join(lost, prooferr.ErrUncertainDurability),
		errors.Join(lost, &claimCleanupError{lost}),
	} {
		if CleanLoss(lost, err) || CleanLoss(err, lost) {
			t.Fatalf("treated incomplete or failed claim as clean: %v", err)
		}
	}
}
