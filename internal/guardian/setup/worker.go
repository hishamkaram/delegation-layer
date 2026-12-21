package setup

import (
	"context"
	"os/exec"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/pidvacancy"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
)

// withWorkerProcessDefaults fills the worker process seams with the production
// process and internal/lifetime operations.
func withWorkerProcessDefaults(options Options) Options {
	if options.ObserveWorker == nil {
		options.ObserveWorker = func(cmd *exec.Cmd) (processidentity.ProcessRef, error) {
			if cmd == nil || cmd.Process == nil {
				return processidentity.ProcessRef{}, ErrInvalid
			}
			return processwatch.ObserveStartedProcess(cmd.Process.Pid)
		}
	}
	if options.StartWorker == nil {
		options.StartWorker = func(cmd *exec.Cmd) error {
			return cmd.Start()
		}
	}
	if options.WaitWorker == nil {
		options.WaitWorker = func(cmd *exec.Cmd) error {
			return cmd.Wait()
		}
	}
	if options.AwaitWorkerAbsent == nil {
		options.AwaitWorkerAbsent = processwatch.WaitProcessAbsent
	}
	if options.AwaitWorkerPIDVacant == nil {
		options.AwaitWorkerPIDVacant = pidvacancy.Wait
	}
	if options.AbortWorker == nil || options.KillUnwaitedWorker == nil {
		bindWorker(&options)
	}
	return options
}

// Capture the actual start and wait callbacks together. A custom Wait can
// reap the child just as cmd.Wait can, so it must share the abort interlock.
func bindWorker(options *Options) {
	worker, start, wait := options.Worker, options.StartWorker, options.WaitWorker
	var child lifetime.OwnedChild
	options.StartWorker = func(cmd *exec.Cmd) error {
		if cmd != worker || child != nil {
			return ErrInvalid
		}
		owned, err := lifetime.StartOwnedChild(cmd, start, wait)
		if err == nil {
			child = owned
		}
		return err
	}
	options.WaitWorker = func(cmd *exec.Cmd) error {
		if cmd != worker || child == nil {
			return ErrInvalid
		}
		return child.Wait()
	}
	if options.AbortWorker == nil {
		options.AbortWorker = func(ctx context.Context, ref processidentity.ProcessRef) error {
			if child == nil {
				return ErrInvalid
			}
			return child.Abort(ctx, ref)
		}
	}
	if options.KillUnwaitedWorker == nil {
		options.KillUnwaitedWorker = func(cmd *exec.Cmd) error {
			if cmd != worker || child == nil {
				return ErrInvalid
			}
			return child.KillUnwaited()
		}
	}
}
