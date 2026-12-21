package settlementnative

import (
	"context"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// OperatorDispositionNative supplies positive native observations while the
// storage owner retains all task exclusions. Unknown facts must fail closed.
type OperatorDispositionNative interface {
	CurrentBootID() (string, error)
	SameBoot(recorded, current string) bool
	ProcessAbsent(pid int, start string) (bool, error)
}

// Require checks the cooperative task scope before settlement. The caller
// holds the exclusions and has already established the exact queue identity.
func Require(ctx context.Context, evidence lifetimeclosure.LifetimeEvidence, native OperatorDispositionNative) error {
	if err := cooperative(evidence); err != nil {
		return err
	}
	registration, worker := evidence.Registration, evidence.Worker
	if err := ctx.Err(); err != nil {
		return err
	}
	boot, err := native.CurrentBootID()
	if err != nil {
		return err
	}
	if err = bootMatches(registration, worker, boot, native.SameBoot); err != nil {
		return err
	}
	if err = requireOperatorProcessAbsent(ctx, native, worker.PID, worker.ProcessStart); err != nil {
		return err
	}
	for _, launch := range evidence.Launches {
		if err = requireOperatorProcessAbsent(ctx, native, launch.PID, launch.ProcessStart); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func requireOperatorProcessAbsent(ctx context.Context, native OperatorDispositionNative, pid int, start string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	absent, err := native.ProcessAbsent(pid, start)
	if err != nil {
		return err
	}
	if !absent {
		return fmt.Errorf("%w: an exact recorded worker or launch is still live", task.ErrLockBusy)
	}
	return ctx.Err()
}

func cooperative(evidence lifetimeclosure.LifetimeEvidence) error {
	registration, worker := evidence.Registration, evidence.Worker
	if registration == nil || worker == nil || registration.Assurance != lifetimerecord.LifetimeAssuranceCooperative || registration.ScopeKind != lifetimerecord.LifetimeScopeProcessGroup || registration.OwnerKind != lifetimerecord.LifetimeOwnerTask {
		return fmt.Errorf("%w: settlement requires an unresolved cooperative task lifetime", task.ErrEvidenceFault)
	}
	return nil
}

func bootMatches(registration *lifetimerecord.LifetimeRegistrationRecord, worker *lifetimerecord.LifetimeWorkerRecord, boot string, sameBoot func(string, string) bool) error {
	if !sameBoot(registration.BootID, boot) || !sameBoot(worker.BootID, boot) {
		return fmt.Errorf("%w: settlement requires verified current-boot identities; use explicit recovery for a previous boot", taskfault.ErrIdentityMismatch)
	}
	return nil
}
