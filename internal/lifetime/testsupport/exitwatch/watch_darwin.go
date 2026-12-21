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

type Watch struct {
	fd       int
	observed bool
}

func New(ref processidentity.ProcessRef) (*Watch, error) {
	fd, err := unix.Kqueue()
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(fd)
	event := unix.Kevent_t{Ident: uint64(ref.PID()), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}
	_, err = unix.Kevent(fd, []unix.Kevent_t{event}, nil, nil)
	if err != nil {
		return nil, errors.Join(err, unix.Close(fd))
	}
	present, observeErr := processwatch.ProcessPresent(ref)
	if observeErr != nil || !present {
		return nil, errors.Join(errors.New("actor changed before kqueue registration"), observeErr, unix.Close(fd))
	}
	return &Watch{fd: fd}, nil
}

func (w *Watch) Wait(ctx context.Context) error {
	return w.waitWithKevent(ctx, unix.Kevent)
}

func (w *Watch) waitWithKevent(ctx context.Context, keventCall func(int, []unix.Kevent_t, []unix.Kevent_t, *unix.Timespec) (int, error)) error {
	return scopepoll.UntilEmpty(ctx, 10*time.Millisecond, func() (bool, error) {
		if w.observed {
			return true, nil
		}
		var event [1]unix.Kevent_t
		n, err := keventCall(w.fd, nil, event[:], &unix.Timespec{})
		if n <= 0 {
			if shutdownLeaseBareInterrupt(err) {
				return false, nil
			}
			if err != nil {
				return false, fmt.Errorf("kqueue exit wait fd=%d count=%d: %w", w.fd, n, err)
			}
			if n < 0 {
				return false, fmt.Errorf("unexpected kqueue event count %d", n)
			}
			return false, nil
		}
		if n != 1 || event[0].Flags&unix.EV_ERROR != 0 || event[0].Fflags&unix.NOTE_EXIT == 0 {
			return false, errors.Join(errors.New("unexpected native process exit event"), err)
		}
		// EV_ONESHOT was consumed. Latch the validated event even if an impossible
		// positive-count/error pair is returned; retain that fault, never retry it.
		w.observed = true
		if err != nil {
			return false, fmt.Errorf("kqueue delivered exit event with error: %w", err)
		}
		return true, nil
	}, scopepoll.Sleep)
}

func (w *Watch) Close() error { return unix.Close(w.fd) }
