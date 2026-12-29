package exitwatch

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/testutil/deadlinefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestShutdownLeaseKeventInterruptedWait(t *testing.T) {
	watch := &Watch{fd: 123}
	calls := 0
	err := watch.waitWithKevent(t.Context(), func(fd int, changes, events []unix.Kevent_t, timeout *unix.Timespec) (int, error) {
		calls++
		if fd != 123 || len(changes) != 0 || len(events) != 1 || timeout == nil || *timeout != (unix.Timespec{}) {
			t.Fatal("wait changed handle/registration/deadline")
		}
		if calls == 1 {
			return -1, unix.EINTR
		}
		events[0].Fflags = unix.NOTE_EXIT
		return 1, nil
	})
	if err != nil || calls != 2 || !watch.observed {
		t.Fatalf("interrupted same-handle wait calls=%d observed=%t err=%v", calls, watch.observed, err)
	}
}

func TestShutdownLeaseKeventInterruptRespectsOriginalContext(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		t.Run(fmt.Sprint(deadline), func(t *testing.T) {
			ctx, cancel := deadlinefixture.NewControllableDeadlineContext(t.Context(), hanglimit.Duration)
			defer cancel()
			watch := &Watch{fd: 123}
			calls := 0
			err := watch.waitWithKevent(ctx, func(int, []unix.Kevent_t, []unix.Kevent_t, *unix.Timespec) (int, error) {
				calls++
				if deadline {
					ctx.Expire()
				} else {
					cancel()
				}
				return -1, unix.EINTR
			})
			expected := context.Canceled
			if deadline {
				expected = context.DeadlineExceeded
			}
			if !errors.Is(err, expected) || calls == 0 {
				t.Fatalf("original context calls=%d err=%v, want %v", calls, err, expected)
			}
		})
	}
}

func TestShutdownLeaseKeventPreservesFaultsAndLatchesEvent(t *testing.T) {
	for _, test := range []struct {
		name         string
		count        int
		fault        error
		wantObserved bool
	}{
		{name: "native error", count: -1, fault: unix.EBADF},
		{name: "positive count and interrupt", count: 1, fault: unix.EINTR, wantObserved: true},
		{name: "joined error", count: -1, fault: errors.Join(unix.EINTR, unix.EBADF)},
		{name: "invalid event with fault", count: 1, fault: unix.EBADF},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			watch := &Watch{fd: 123}
			err := watch.waitWithKevent(t.Context(), func(_ int, _ []unix.Kevent_t, events []unix.Kevent_t, _ *unix.Timespec) (int, error) {
				calls++
				if test.wantObserved {
					events[0].Fflags = unix.NOTE_EXIT
				}
				return test.count, test.fault
			})
			if calls != 1 || !errors.Is(err, test.fault) || watch.observed != test.wantObserved {
				t.Fatalf("fault retried/lost event: calls=%d observed=%t err=%v", calls, watch.observed, err)
			}
		})
	}
}
