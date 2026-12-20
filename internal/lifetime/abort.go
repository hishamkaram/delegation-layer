package lifetime

import (
	"context"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// AbortOwnedChild sends SIGKILL to the caller's own started child, matched by
// its exact recorded identity at signal time. It exists only for a child the
// caller never acknowledged, so the child cannot have launched governed work.
// The child's Wait may run concurrently: a child that already exited, or a
// reused PID, is not signalled. process is the child's own handle; where the
// platform can, the signal goes through it, so a concurrent reap can never
// redirect the signal to a later process with the same PID.
func AbortOwnedChild(ctx context.Context, process *os.Process, ref processidentity.ProcessRef) error {
	if ctx == nil {
		return scopeerr.ErrNilContext
	}
	if err := incarnation.Validate(ref.PID(), ref.StartToken()); err != nil {
		return err
	}
	if process == nil || process.Pid != ref.PID() {
		return fmt.Errorf("%w: child process handle does not match its identity", scopeerr.ErrUnverifiableLaunch)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return abortOwnedChild(ctx, process, ref)
}

// KillUnwaitedChild sends SIGKILL to the caller's own started child whose
// identity could not be observed. It is sound only before any Wait on that
// child begins: until the parent reaps it, the PID cannot be reused.
func KillUnwaitedChild(pid int) error {
	if pid <= 1 {
		return fmt.Errorf("%w: invalid child PID %d", scopeerr.ErrInvalidLaunchRef, pid)
	}
	return killUnwaitedChild(pid)
}
