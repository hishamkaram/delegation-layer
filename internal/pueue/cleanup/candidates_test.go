package cleanup_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/cleanup"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func uncertainCandidate(id int64) error {
	return cleanup.UnprovenCandidate(queuestatus.Job{ID: id}, fmt.Errorf("%w: injected candidate proof", prooferr.ErrUncertainDurability))
}

// Only an error whose every cause is a candidate error over an uncertain
// proof is partial. Any other cause beside it, a wrapper that could carry one,
// or a candidate error over a different failure fails the step whole.
func TestOnlyUncertainCandidateErrorsArePartial(t *testing.T) {
	other := errors.New("authorization refused")
	for _, tc := range []struct {
		name    string
		err     error
		partial bool
	}{
		{name: "nested joins", err: errors.Join(uncertainCandidate(0), errors.Join(uncertainCandidate(1), nil)), partial: true},
		{name: "beside another cause", err: errors.Join(uncertainCandidate(0), other)},
		{name: "wrapped", err: fmt.Errorf("prepare: %w", uncertainCandidate(0))},
		{name: "not uncertain", err: &cleanup.CandidateError{JobID: 0, Err: other}},
		{name: "empty join", err: errors.Join(nil)},
		{name: "other cause", err: other},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var capture cleanup.Candidates
			if got := capture.RecordFaults(tc.err); got != tc.partial || (capture.Faults() != nil) != tc.partial {
				t.Fatalf("partial=%t faults=%v, want partial=%t", got, capture.Faults(), tc.partial)
			}
		})
	}
}
