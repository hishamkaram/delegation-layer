package exitwatch

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopepoll"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"golang.org/x/sys/unix"
)

type Watch struct{ fd int }

func New(ref processidentity.ProcessRef) (*Watch, error) {
	fd, err := unix.PidfdOpen(ref.PID(), 0)
	if err != nil {
		return nil, err
	}
	present, observeErr := processwatch.ProcessPresent(ref)
	if observeErr != nil || !present {
		return nil, errors.Join(errors.New("actor changed before pidfd registration"), observeErr, unix.Close(fd))
	}
	return &Watch{fd: fd}, nil
}

func (w *Watch) Wait(ctx context.Context) error {
	return w.waitWithPoll(ctx, unix.Poll)
}

func (w *Watch) waitWithPoll(ctx context.Context, pollCall func([]unix.PollFd, int) (int, error)) error {
	return scopepoll.UntilEmpty(ctx, 10*time.Millisecond, func() (bool, error) {
		poll := []unix.PollFd{{Fd: int32(w.fd), Events: unix.POLLIN}}
		n, err := pollCall(poll, 0)
		// EINTR reports no event. Keep the SAME pidfd and original context; the
		// existing cancellable polling loop owns the next observation.
		if n <= 0 && shutdownLeaseBareInterrupt(err) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("pidfd exit Poll fd=%d count=%d: %w", w.fd, n, err)
		}
		if n < 0 || n > len(poll) {
			return false, fmt.Errorf("unexpected pidfd event count %d", n)
		}
		if n > 0 && poll[0].Revents&unix.POLLIN == 0 {
			return false, fmt.Errorf("unexpected pidfd events %d", poll[0].Revents)
		}
		return n > 0, nil
	}, scopepoll.Sleep)
}

func (w *Watch) Close() error { return unix.Close(w.fd) }
