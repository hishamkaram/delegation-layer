// Package childcustody orders Linux worker abortion against the child's reap.
package childcustody

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procfs"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"golang.org/x/sys/unix"
)

type gate struct {
	process     *os.Process
	pid         int
	withHandle  func(func(uintptr)) error
	probe       func(int, int) error
	kill        func() error
	mu          sync.Mutex
	handed      bool
	unavailable error
}

// Bind pairs the original command's Wait with abort. The only numeric
// operation is a closure already bound to that same, unreaped child.
func Bind(process *os.Process, wait, kill func() error, probe func(int, int) error) (func() error, func(context.Context, processidentity.ProcessRef) error) {
	g := &gate{process: process, pid: process.Pid, withHandle: process.WithHandle, probe: probe, kill: kill}
	return func() error { return g.reap(wait) }, g.abort
}

func (g *gate) reap(wait func() error) error {
	err := g.withHandle(func(uintptr) {})
	if err == nil || errors.Is(err, os.ErrProcessDone) {
		return wait()
	}
	if !errors.Is(err, os.ErrNoHandle) {
		return errors.Join(err, wait())
	}
	// Never hold mu during blocking waitid. Even a waiter that arrived first
	// must allow a concurrent abort to end a stalled worker.
	unavailable := g.awaitExit()
	g.mu.Lock()
	g.unavailable = unavailable
	g.handed = true
	g.mu.Unlock()
	return wait()
}

func (g *gate) awaitExit() error {
	const maxDelay = 100 * time.Millisecond
	for delay := time.Millisecond; ; delay = min(2*delay, maxDelay) {
		err := g.probe(g.pid, 0)
		switch {
		case err == nil, errors.Is(err, unix.ECHILD):
			return nil
		case waitidUnavailable(err):
			return unsupported(g.pid, err)
		}
		// Transient errors never authorize a reap. Retry at a bounded rate
		// without delaying the abort owner behind this probe.
		time.Sleep(delay)
	}
}

func waitidUnavailable(err error) bool {
	return errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) ||
		errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES)
}

func unsupported(pid int, err error) error {
	return fmt.Errorf("%w: waitid unavailable for child %d: %w", scopeerr.ErrUnsupported, pid, err)
}

func (g *gate) abort(ctx context.Context, ref processidentity.ProcessRef) error {
	if allowed, err := g.verify(ctx, ref); !allowed {
		return err
	}
	var delivery error
	err := g.withHandle(func(handle uintptr) {
		if delivery = ctx.Err(); delivery == nil {
			delivery = unix.PidfdSendSignal(int(handle), unix.SIGKILL, nil, 0)
		}
	})
	switch {
	case errors.Is(err, os.ErrNoHandle):
		return g.abortUnreaped(ctx, ref)
	case errors.Is(err, os.ErrProcessDone):
		return nil
	case err != nil:
		return fmt.Errorf("access child %d handle: %w", g.pid, err)
	case delivery != nil && !errors.Is(delivery, unix.ESRCH):
		return fmt.Errorf("signal child %d: %w", g.pid, delivery)
	default:
		return nil
	}
}

func (g *gate) abortUnreaped(ctx context.Context, ref processidentity.ProcessRef) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.handed {
		return g.unavailable
	}
	// The first probe may predate ownership of the reap gate. Repeat both
	// checks under the gate and keep it until delivery has returned.
	if allowed, err := g.verify(ctx, ref); !allowed {
		return err
	}
	return g.kill()
}

func (g *gate) verify(ctx context.Context, ref processidentity.ProcessRef) (bool, error) {
	if g.pid <= 1 || g.pid != ref.PID() || g.process.Pid != g.pid {
		return false, scopeerr.ErrUnverifiableLaunch
	}
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		err := g.probe(g.pid, unix.WNOHANG)
		switch {
		case errors.Is(err, unix.EINTR):
			continue
		case errors.Is(err, unix.ECHILD):
			return false, nil
		case waitidUnavailable(err):
			return false, unsupported(g.pid, err)
		case err != nil:
			return false, fmt.Errorf("probe child %d before its signal: %w", g.pid, err)
		}
		break
	}
	present, zombie, token, err := procfs.Inspect(g.pid)
	if err != nil || !present || zombie || !incarnation.Matches(token, ref.StartToken()) {
		return false, err
	}
	if err = ctx.Err(); err != nil {
		return false, err
	}
	return true, nil
}
