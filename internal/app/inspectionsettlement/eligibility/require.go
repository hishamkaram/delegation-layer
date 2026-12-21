package eligibility

import (
	"context"
	"time"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	inspectionmaintenance "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Journal-owned eligibility is checked before transport: automatic recovery
// and terminal evidence never depend on removed executables or reused queue IDs.
func Require(ctx context.Context, store *taskdir.Store, id string) error {
	return inspectionop.ObserveMaintenanceContext(ctx, store, id, inspectionmaintenance.MaintenanceQueue{}, processwatch.NativeObservation{}, taskdir.ProveControlReads, func(observed inspectionop.MaintenanceObservation) error {
		_, proofErr := guardianclosure.ReadAuxiliaryClosureProof(ctx, observed.Lifetime.Records)
		if proofErr != nil && !guardianclosure.ProofPendingOnly(proofErr) {
			return proofErr
		}
		if observed.HistoricalExit || proofErr == nil {
			return &controlfact.ControlFactError{ResourceKind: "inspection", ResourceID: id, FactKind: "maintenance_eligibility", Name: "terminal evidence", ReasonCode: "maintenance_already_eligible", NextAction: "run_supervisor_ensure_owner", Cause: task.ErrTerminalTask}
		}
		if observed.RecoveryPending {
			return &controlfact.ControlFactError{ResourceKind: "inspection", ResourceID: id, FactKind: "lifetime_recovery", Name: "tracked inspection", ReasonCode: "automatic_recovery_available", NextAction: "run_supervisor_ensure_owner", Cause: guardianclosure.ErrProofPending}
		}
		if observed.Lifetime.PreparationOnly {
			reason, action := "awaiting_deadline", "wait_for_deadline"
			if !time.Now().Before(observed.Deadline) {
				reason, action = "automatic_recovery_available", "run_supervisor_ensure_owner"
			}
			return &controlfact.ControlFactError{ResourceKind: "inspection", ResourceID: id, FactKind: "lifetime_recovery", Name: "unstarted inspection", ReasonCode: reason, NextAction: action, Cause: guardianclosure.ErrProofPending}
		}
		return nil
	})
}
