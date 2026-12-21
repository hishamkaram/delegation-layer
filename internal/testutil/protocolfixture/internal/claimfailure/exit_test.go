package claimfailure

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// A claim refusal joined with a failed proof is unproven: the fixture reports
// uncertainty (13), never the refusal's own exit code.
func TestClaimErrorReportsUncertaintyBeforeAnyClass(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"already", task.ErrAlreadySubmitted, 10},
		{"already beside a failed proof", errors.Join(task.ErrAlreadySubmitted, prooferr.ErrUncertainDurability), 13},
		{"permit used", task.ErrPermitAlreadyUsed, 12},
		{"permit used beside a failed proof", errors.Join(task.ErrPermitAlreadyUsed, prooferr.ErrUncertainDurability), 13},
		{"lock busy", task.ErrLockBusy, 10},
		{"lock busy beside a failed proof", errors.Join(task.ErrLockBusy, prooferr.ErrUncertainDurability), 13},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Exit(tc.err, task.ErrAlreadySubmitted, 10); got != tc.want {
				t.Fatalf("claimError(%v) = %d, want %d", tc.err, got, tc.want)
			}
		})
	}
}
