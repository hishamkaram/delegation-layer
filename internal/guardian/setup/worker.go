package setup

import (
	"context"
	"os/exec"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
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
	if options.AbortWorker == nil {
		worker := options.Worker
		options.AbortWorker = func(ctx context.Context, ref processidentity.ProcessRef) error {
			if worker == nil {
				return ErrInvalid
			}
			return lifetime.AbortOwnedChild(ctx, worker.Process, ref)
		}
	}
	if options.AwaitWorkerAbsent == nil {
		options.AwaitWorkerAbsent = processwatch.WaitProcessAbsent
	}
	if options.KillUnwaitedWorker == nil {
		options.KillUnwaitedWorker = func(cmd *exec.Cmd) error {
			if cmd == nil || cmd.Process == nil {
				return ErrInvalid
			}
			return lifetime.KillUnwaitedChild(cmd.Process.Pid)
		}
	}
	return options
}
