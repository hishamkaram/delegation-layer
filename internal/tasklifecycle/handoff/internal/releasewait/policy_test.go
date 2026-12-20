package releasewait

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"golang.org/x/sys/unix"
)

func TestContinuationReleaseContentionRequiresOnlyAcquisitionContention(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{name: "lock-busy", err: task.ErrLockBusy, want: true},
		{name: "active-owner", err: task.ErrSessionBusy},
		{name: "independent-active-owner", err: errors.Join(task.ErrSessionBusy, task.ErrLockBusy)},
		{name: "missing-proof", err: errors.Join(task.ErrNoSeal, task.ErrLockBusy)},
		{name: "corrupt-proof", err: errors.Join(task.ErrEvidenceFault, task.ErrLockBusy)},
		{name: "unlock-io", err: errors.Join(task.ErrLockBusy, unix.EIO)},
		{name: "canceled", err: errors.Join(task.ErrLockBusy, context.Canceled)},
		{name: "deadline", err: errors.Join(task.ErrLockBusy, context.DeadlineExceeded)},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := Contended(test.err); got != test.want {
				t.Fatalf("retry permission=%v, want %v for %v", got, test.want, test.err)
			}
		})
	}
}
