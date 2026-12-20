package guardianrun

import (
	"context"
	"errors"
	"log"

	"github.com/hishamkaram/delegation-layer/internal/app/guardianworkspace"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	remotecapture "github.com/hishamkaram/delegation-layer/internal/remote/payload/capture"

	"github.com/hishamkaram/delegation-layer/internal/app/storecustody"

	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"

	"github.com/hishamkaram/delegation-layer/internal/app/maintenancewake"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"

	"github.com/hishamkaram/delegation-layer/internal/guardian"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

func (runtime Runtime) Complete(lifetimeOwner *guardian.Guardian, closure guardianclosure.DurableClosureRecords, privateSupervisor bool, store *taskdir.Store, parsed runnerargs.Values) error {
	guardianErr := lifetimeOwner.Run(context.Background())
	if closure != nil {
		// Act on whatever closure the run proved, even after a run error; a
		// custody fault never replaces the guardian's own result. Any private
		// recovery wake is durable before either return below. Only ordinary
		// private custody moves to the elected maintenance owner, launched with
		// the normalized executable and the captured scope.
		if privateSupervisor && !parsed.Inspection {
			options := runtime.Maintenance()
			if err := maintenancewake.HandOffGuardian(store.Root, closure, options); err != nil {
				log.Printf("delegate: lifetime custody handoff deferred: %v", err)
			}
		} else {
			maintenancewake.ReleaseGuardian(store.Root, closure, privateSupervisor)
		}
	}
	if parsed.Inspection {
		return guardianErr
	}
	if !parsed.WorkspaceOperation {
		td, openErr := store.OpenTask(parsed.TaskID)
		if openErr == nil {
			_, captureErr := remotecapture.CaptureOutputs(context.Background(), store, td)
			captureErr = errors.Join(captureErr, td.Close())
			if captureErr != nil {
				log.Printf("delegate: remote output capture deferred: %v", captureErr)
			}
		} else {
			log.Printf("delegate: remote capture task unavailable: %v", openErr)
		}
	}
	wakeErr := guardianworkspace.Reconcile(store, parsed, runtime.Workspace)
	if storecustody.Retained(wakeErr, store) {
		return errors.Join(guardianErr, wakeErr)
	}
	if wakeErr != nil && (!errors.Is(wakeErr, workspace.ErrPending) || !workspacepending.PendingError(wakeErr)) {
		// Capture remains recoverable without rewriting the provider result.
		log.Printf("delegate: workspace capture deferred: %v", wakeErr)
	}
	return guardianErr
}
