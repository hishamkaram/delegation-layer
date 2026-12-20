package restartcustody

import (
	"context"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Observe(ctx context.Context, root string, target pueue.ExecutionTarget, wait infrastructure.DaemonWaitOwner) (infrarestart.RuntimeRestartCustody, error) {
	if target.State() == pueue.ExecutionTargetAbsent {
		return infrarestart.RuntimeRestartCustodyUnavailable, nil
	}
	if target.State() != pueue.ExecutionTargetRunning {
		return infrarestart.RuntimeRestartCustodyUnknown, infraorigin.ErrIdentity
	}
	owner, ok := wait.(runtimeRestartCustodyOwner)
	if !ok {
		return infrarestart.RuntimeRestartCustodyUnavailable, nil
	}
	birth, err := processidentity.NewProcessRef(target.PID(), target.StartToken())
	if err != nil {
		return infrarestart.RuntimeRestartCustodyUnknown, err
	}
	_, err = owner.RequireRuntimeRestartCustody(ctx, root, birth)
	return Classify(err)
}

func Classify(err error) (infrarestart.RuntimeRestartCustody, error) {
	if err == nil {
		return infrarestart.RuntimeRestartCustodyAvailable, nil
	}
	retained := prooferr.AnyErrorNode(err, func(node error) bool {
		_, resident := node.(interface{ RetainsResidentCleanup() })
		return resident
	}) || taskdir.CleanupHasRetainedStore(err)
	if !retained && waitcustody.Only(err) {
		return infrarestart.RuntimeRestartCustodyUnavailable, nil
	}
	return infrarestart.RuntimeRestartCustodyUnknown, err
}

func Compare(before, after pueue.ExecutionTarget) error {
	if before.State() != after.State() {
		return infraorigin.ErrIdentity
	}
	if before.State() == pueue.ExecutionTargetAbsent {
		return nil
	}
	if before.State() != pueue.ExecutionTargetRunning {
		return infraorigin.ErrIdentity
	}
	first, err := processidentity.NewProcessRef(before.PID(), before.StartToken())
	if err != nil {
		return err
	}
	second, err := processidentity.NewProcessRef(after.PID(), after.StartToken())
	if err != nil {
		return err
	}
	same, err := processidentity.SameProcess(first, second)
	if err != nil || !same {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return nil
}

// runtimeRestartCustodyOwner is the resident's restart custody port: direct
// Wait custody, or custody qualified through released predecessors (#215).
// The surrounding execution-target reads supply the authenticated peer proof.
type runtimeRestartCustodyOwner interface {
	RequireRuntimeRestartCustody(context.Context, string, processidentity.ProcessRef) (bool, error)
}
