package settlement

import (
	"context"
	"fmt"

	settlementrecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/facterr"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/settlementnative"
)

func RequireCooperative(id string, evidence lifetimeclosure.LifetimeEvidence) error {
	reg, worker := evidence.Registration, evidence.Worker
	for _, missing := range []struct {
		name   string
		absent bool
	}{{controlpath.IntentName, evidence.Intent == nil}, {controlpath.RegistrationName, reg == nil}, {controlpath.WorkerName, worker == nil}} {
		if missing.absent {
			return facterr.Evidence(id, missing.name, "missing_evidence_record", task.ErrEvidenceFault)
		}
	}
	if reg.OwnerKind != lifetimerecord.LifetimeOwnerInspection || reg.Assurance != lifetimerecord.LifetimeAssuranceCooperative || reg.ScopeKind != lifetimerecord.LifetimeScopeProcessGroup {
		return facterr.Evidence(id, controlpath.RegistrationName, "inspection_settlement_unsupported_lifetime", task.ErrEvidenceFault)
	}
	return nil
}

func requireMaintenanceProcessAbsent(ctx context.Context, native settlementnative.OperatorDispositionNative, pid int, start string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	gone, err := native.ProcessAbsent(pid, start)
	if err != nil {
		return err
	}
	if !gone {
		return fmt.Errorf("%w: recorded inspection process remains live", task.ErrLockBusy)
	}
	return nil
}

func RequireNative(ctx context.Context, subject settlementrecord.MaintenanceDispositionSubject, evidence lifetimeclosure.LifetimeEvidence, native settlementnative.OperatorDispositionNative) error {
	if native == nil {
		return task.ErrInvalidPermit
	}
	boot, err := native.CurrentBootID()
	if err != nil {
		return facterr.Evidence(subject.OperationID, "current_boot_identity", "native_observation_failed", err)
	}
	if !native.SameBoot(subject.BootID, boot) || evidence.Worker == nil || !native.SameBoot(evidence.Worker.BootID, boot) {
		return facterr.Evidence(subject.OperationID, "recorded_boot_identity", "inspection_settlement_requires_current_boot", taskfault.ErrIdentityMismatch)
	}
	if err = requireMaintenanceProcessAbsent(ctx, native, evidence.Worker.PID, evidence.Worker.ProcessStart); err != nil {
		return facterr.Native(subject.OperationID, controlpath.WorkerName, err)
	}
	for _, launch := range evidence.Launches {
		if err = requireMaintenanceProcessAbsent(ctx, native, launch.PID, launch.ProcessStart); err != nil {
			return facterr.Native(subject.OperationID, controlpath.LaunchName(launch.Sequence), err)
		}
	}
	return ctx.Err()
}
