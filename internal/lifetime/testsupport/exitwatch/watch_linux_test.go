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

func TestShutdownLeasePollInterruptedWait(t *testing.T) {
	watch := &Watch{fd: 123}
	calls := 0
	err := watch.waitWithPoll(t.Context(), func(fds []unix.PollFd, timeout int) (int, error) {
		calls++
		if len(fds) != 1 || fds[0].Fd != 123 || timeout != 0 {
			t.Fatalf("wait retargeted/reset syscall: %+v timeout=%d", fds, timeout)
		}
		if calls == 1 {
			return -1, unix.EINTR
		}
		fds[0].Revents = unix.POLLIN
		return 1, nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("interrupted same-handle wait calls=%d err=%v", calls, err)
	}
}

func TestShutdownLeasePollInterruptRespectsOriginalContext(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		t.Run(fmt.Sprint(deadline), func(t *testing.T) {
			ctx, cancel := deadlinefixture.NewControllableDeadlineContext(t.Context(), hanglimit.Duration)
			defer cancel()
			watch := &Watch{fd: 123}
			calls := 0
			err := watch.waitWithPoll(ctx, func([]unix.PollFd, int) (int, error) {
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

func TestShutdownLeasePollPreservesFaults(t *testing.T) {
	for _, test := range []struct {
		name  string
		count int
		fault error
	}{
		{name: "native error", count: -1, fault: unix.EBADF},
		{name: "positive count and interrupt", count: 1, fault: unix.EINTR},
		{name: "joined error", count: -1, fault: errors.Join(unix.EINTR, unix.EBADF)},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			watch := &Watch{fd: 123}
			err := watch.waitWithPoll(t.Context(), func([]unix.PollFd, int) (int, error) { calls++; return test.count, test.fault })
			if calls != 1 || !errors.Is(err, test.fault) {
				t.Fatalf("fault retried/lost calls=%d err=%v", calls, err)
			}
		})
	}
}
