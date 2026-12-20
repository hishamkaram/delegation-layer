package exectarget

import (
	"context"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorselection "github.com/hishamkaram/delegation-layer/internal/supervisor/selection"
)

// Resolver names the process that would run the admitted task:
// the verified private daemon, or this process when no private daemon exists
// yet and admission would start one that inherits this process's scope.
type Resolver struct {
	Selection supervisorconfiguration.AdmissionSelection
	Root      string
	Runtime   supervisorconfiguration.AdmissionOptions
}

func (r Resolver) ResolveTarget(ctx context.Context) (resourceadmission.Target, error) {
	target, err := supervisorselection.ObserveAdmissionExecutionTarget(ctx, r.Selection, r.Root, r.Runtime)
	if err != nil {
		return resourceadmission.Target{}, err
	}
	switch target.State() {
	case pueue.ExecutionTargetRunning:
		return resourceadmission.Target{Identity: fmt.Sprintf("supervisor:%d:%s", target.PID(), target.StartToken()), PID: target.PID()}, nil
	case pueue.ExecutionTargetAbsent:
		pid := os.Getpid()
		return resourceadmission.Target{Identity: fmt.Sprintf("caller:%d", pid), PID: pid}, nil
	case pueue.ExecutionTargetUnknown:
	}
	return resourceadmission.Target{}, pueue.ErrExecutionTargetUnverified
}
