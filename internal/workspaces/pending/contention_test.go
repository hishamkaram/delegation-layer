package pending

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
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

// The capture that an expired observer waited for is still to come when its
// supervisor is only starting. A live observer or another fault is not pending.
func TestPendingAtDeadlineKeepsAStartingSupervisorPending(t *testing.T) {
	starting := startcontention.InProgress(task.ErrLockBusy)
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	for name, tc := range map[string]struct {
		observer context.Context
		err      error
		want     bool
	}{
		"expired observer":              {expired, starting, true},
		"live observer":                 {t.Context(), starting, false},
		"another busy lock":             {expired, task.ErrLockBusy, false},
		"fault beside the start":        {expired, errors.Join(starting, errors.New("close failed")), false},
		"cancellation beside the start": {expired, errors.Join(starting, context.Canceled), false},
	} {
		got := PendingAtDeadline(tc.observer, tc.err)
		if !errors.Is(got, tc.err) || PendingError(got) != tc.want {
			t.Errorf("%s: %v, pending %t, want %t", name, got, PendingError(got), tc.want)
		}
	}
}
