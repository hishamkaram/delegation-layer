package pueue

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/inspectiontarget"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// PrivateUpgradeInspectionTargetWithLock derives eligibility from the exact
// completed record, never from a transitive successor. Historical A with a
// different current target or a current Drain is a read-only non-candidate.
// An empty operation selects ordinary current-generation maintenance only.
func PrivateUpgradeInspectionTargetWithLock(ctx context.Context, root taskdir.RootPin, operation upgradestate.UpgradeOperationID) (supervisorref.SupervisorRef, bool, error) {
	if err := requirePrivateMaintenanceLease(ctx, root.Root()); err != nil {
		return supervisorref.SupervisorRef{}, false, err
	}
	if err := controlpin.Check(ctx, root); err != nil {
		return supervisorref.SupervisorRef{}, false, err
	}
	if operation != "" {
		if _, err := upgradestate.ParseUpgradeOperationID(string(operation)); err != nil {
			return supervisorref.SupervisorRef{}, false, err
		}
	}
	_, active, err := drainread.Read(root, "")
	if err != nil || active {
		return supervisorref.SupervisorRef{}, false, err
	}
	published, found, err := bindingrecord.Read(root.Root())
	if err != nil || !found {
		return supervisorref.SupervisorRef{}, false, err
	}
	current, err := inspectionUpgradeOperationCurrent(ctx, root, operation, published)
	if err != nil || !current {
		return supervisorref.SupervisorRef{}, false, err
	}
	facts, err := generationfacts.Load(root.Root())
	if err != nil {
		return supervisorref.SupervisorRef{}, false, err
	}
	ready, err := facts.InspectionReady(published)
	if err != nil || !ready {
		return supervisorref.SupervisorRef{}, false, err
	}
	return published, true, ctx.Err()
}

// The canonical writer appends every completed native transition. A later
// ordinary transition also prevents an earlier upgrade from lending authority.
func inspectionUpgradeOperationCurrent(ctx context.Context, root taskdir.RootPin, operation upgradestate.UpgradeOperationID, published supervisorref.SupervisorRef) (bool, error) {
	if operation == "" {
		return true, nil
	}
	observed, retained, err := upgradeview.Observe(ctx, root, operation)
	if err != nil || !retained || !observed.Completed {
		return false, prooferr.Classify(upgradestate.ErrPrivateUpgradeNotRetained, err)
	}
	if observed.Target != published {
		return false, nil
	}
	latest, err := migrationhistory.Latest(root.Root())
	return err == nil && latest.UpgradeGeneration.OperationID == operation, err
}

// ProbePrivateUpgradeInspectionWithLock never prepares or starts a daemon.
// The selected pair and installed callback must still be the exact completed
// target. A nil eligible client means the existing endpoint is not ready.
func ProbePrivateUpgradeInspectionWithLock(ctx context.Context, root taskdir.RootPin, operation upgradestate.UpgradeOperationID, selectPair CompatiblePairSelector, options Options) (*Client, bool, error) {
	if err := requirePrivateUpgradeAuthority(ctx, root, options); err != nil {
		return nil, false, err
	}
	target, eligible, err := PrivateUpgradeInspectionTargetWithLock(ctx, root, operation)
	if err != nil || !eligible {
		return nil, eligible, err
	}
	if err = inspectiontarget.Check(ctx, root.Root(), target, selectPair, options.PrivateTerminalEventRunner); err != nil {
		return nil, false, err
	}
	client, err := ProbeSavedPrivateMaintenanceWithLock(ctx, root.Root(), target, options, selectPair)
	if client != nil && client.Binding() != target {
		err = prooferr.Classify(protocol.ErrBinding, err)
		return nil, true, errors.Join(err, client.CloseAfterPending(err))
	}
	if client != nil && err == nil && operation != "" {
		latest, readErr := migrationhistory.Latest(root.Root())
		err = readErr
		if err == nil {
			err = client.verifyPrivateUpgradeSuccessor(ctx, root.Root(), latest)
		}
		if err != nil {
			return nil, true, errors.Join(err, client.CloseAfterPending(err))
		}
	}
	return client, true, err
}

// CheckPrivateUpgradeReadyCurrentWithLock is the pre-effect fence for the
// explicit current-admission intent. No publication replay or preparation may
// precede it. A's completed process birth is history; ordinary restart owns the
// current runtime's Start/Wait after this exact target/currency check.
func CheckPrivateUpgradeReadyCurrentWithLock(ctx context.Context, root taskdir.RootPin, operation upgradestate.UpgradeOperationID, selectPair CompatiblePairSelector, options Options) (observed upgradestate.PrivateUpgradeObservation, resultErr error) {
	if err := requirePrivateUpgradeAuthority(ctx, root, options); err != nil {
		return observed, err
	}
	var found bool
	observed, found, resultErr = upgradeview.Observe(ctx, root, operation)
	if resultErr != nil || !found || !observed.Completed || operation == "" {
		return upgradestate.PrivateUpgradeObservation{}, prooferr.Classify(upgradestate.ErrPrivateUpgradeOperation, resultErr)
	}
	latest, historyErr := migrationhistory.Latest(root.Root())
	facts, factsErr := generationfacts.Load(root.Root())
	bootstrap, bootstrapFound, bootstrapErr := bootstraprecord.Read(root.Root())
	publication, publishing, publicationErr := identityrecord.ReadPublication(root.Root())
	if err := errors.Join(historyErr, factsErr, bootstrapErr, publicationErr, facts.InspectionReadFaults()); err != nil {
		return observed, err
	}
	if err := facts.CheckReadyCurrent(bootstrap, bootstrapFound, publication, publishing, observed, latest); err != nil {
		return observed, err
	}
	if err := inspectiontarget.Check(ctx, root.Root(), observed.Target, selectPair, options.PrivateTerminalEventRunner); err != nil {
		return observed, err
	}
	client, err := prepareExactPublishedPair(ctx, observed.Target, options)
	if err != nil {
		return observed, err
	}
	return observed, errors.Join(controlpin.Check(ctx, root), client.Close())
}
