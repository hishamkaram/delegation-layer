package processwatch

import (
	"context"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/hostprocess"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopepoll"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// ObserveProcess records the platform start identity for one live process.
func ObserveProcess(pid int) (processidentity.ProcessRef, error) {
	present, token, err := hostprocess.Live(pid)
	if err != nil {
		return processidentity.ProcessRef{}, err
	}
	if !present {
		return processidentity.ProcessRef{}, fmt.Errorf("%w: process %d is absent", scopeerr.ErrUnverifiableLaunch, pid)
	}
	return processidentity.NewProcessRef(pid, token)
}

// ObserveStartedProcess records a child identity before its single Wait. An
// unreaped zombie remains identity-stable because its PID cannot yet be reused.
func ObserveStartedProcess(pid int) (processidentity.ProcessRef, error) {
	present, token, err := hostprocess.Started(pid)
	if err != nil {
		return processidentity.ProcessRef{}, err
	}
	if !present {
		return processidentity.ProcessRef{}, fmt.Errorf("%w: process %d is absent", scopeerr.ErrUnverifiableLaunch, pid)
	}
	return processidentity.NewProcessRef(pid, token)
}

// ProcessPresent reports whether the exact recorded process remains live. A
// reused PID is not the recorded worker and therefore reports false.
func ProcessPresent(ref processidentity.ProcessRef) (bool, error) {
	if err := incarnation.Validate(ref.PID(), ref.StartToken()); err != nil {
		return false, err
	}
	present, token, err := hostprocess.Live(ref.PID())
	if err != nil || !present {
		return present, err
	}
	observed, err := processidentity.NewProcessRef(ref.PID(), token)
	if err != nil {
		return false, err
	}
	return processidentity.SameProcess(observed, ref)
}

// WaitProcessAbsent waits until the exact worker exits. It never signals the
// process and treats PID reuse as proof that the recorded worker is gone.
func WaitProcessAbsent(ctx context.Context, ref processidentity.ProcessRef) error {
	if ctx == nil {
		return scopeerr.ErrNilContext
	}
	if err := incarnation.Validate(ref.PID(), ref.StartToken()); err != nil {
		return err
	}
	return scopepoll.UntilEmpty(ctx, scopepoll.Interval, func() (bool, error) {
		present, err := ProcessPresent(ref)
		return !present, err
	}, scopepoll.Sleep)
}
