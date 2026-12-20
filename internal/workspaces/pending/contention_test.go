package pending

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// TestUseOwnerContentionRequiresEveryCauseBusy keeps a joined concrete fault
// or a bare deadline out of the observational contention branch.
func TestUseOwnerContentionRequiresEveryCauseBusy(t *testing.T) {
	concrete := errors.New("lease close fault")
	cases := []struct {
		err  error
		want bool
	}{
		{task.ErrLockBusy, true},
		{errors.Join(task.ErrLockBusy, task.ErrLockBusy), true},
		{nil, false},
		{errors.Join(task.ErrLockBusy, concrete), false},
		{errors.Join(task.ErrLockBusy, context.DeadlineExceeded), false},
		{context.DeadlineExceeded, false},
	}
	for _, tc := range cases {
		if got := UseOwnerContended(tc.err); got != tc.want {
			t.Errorf("UseOwnerContended(%v) = %t, want %t", tc.err, got, tc.want)
		}
	}
}
