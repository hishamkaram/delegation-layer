package privateadmission

import (
	"context"
	"fmt"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/migrationfault"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// resolvePrivateAdmissionMigrationWithBootstrapLock repairs only the routing
// journal for a caller that selected the private supervisor. The caller holds
// the root bootstrap lock; private daemon migrations keep their explicit gate.
func resolvePrivateAdmissionMigrationWithBootstrapLock(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, configExisted, endpointProvenLive bool) error {
	err := rejectPrivateAdmissionMigrationBeforeTransition(ctx, store, supervisor, configExisted, endpointProvenLive)
	if !prooferr.DecisionIs(err, supervisorgeneration.ErrExternalInspectionHandoffRequired) {
		return err
	}
	legacy, _, err := inspectiongroup.ProveGroupHead(ctx, store)
	if err != nil {
		return err
	}
	if err = HandoffExternalInspectionGroup(ctx, store, supervisor, legacy, supervisorgeneration.InspectionGroup(store.RootID, supervisor.Binding())); err != nil {
		return err
	}
	// The handoff just made the records this decision rests on durable under
	// the bootstrap lock the caller still holds: preparing the edge proved the
	// root request before writing, and the completed edge was returned only
	// after its own barrier. The gate is repeated for its decision; a second
	// proof of the same records would add nothing.
	return RejectPrivateAdmissionMigrationWithEndpointProof(ctx, store, supervisor, configExisted, endpointProvenLive)
}

// handoffExternalInspectionGroup changes only the inspection journal's head.
// Saved task and inspection bindings remain valid on the external supervisor.
// The caller holds the root bootstrap lock; no daemon migration is authorized.
func HandoffExternalInspectionGroup(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, legacy, successor grouprecord.GroupRequestRecord) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if store == nil || supervisor == nil {
		return task.ErrEvidenceFault
	}
	if supervisorroot.IsPrivateConfig(store.Root, legacy.Supervisor.ConfigPath) || !supervisorroot.IsPrivateConfig(store.Root, successor.Supervisor.ConfigPath) {
		return grouprecord.ErrGroupMigrationUnsupported
	}
	if successor != supervisorgeneration.InspectionGroup(store.RootID, supervisor.Binding()) || legacy.RootID != store.RootID {
		return task.ErrEvidenceFault
	}
	// Completion refuses an unfinished legacy recovery alias, so refuse it
	// before the successor daemon starts or its binding is published.
	if unfinished, err := recoveryalias.Unfinished(store.Root); err != nil || unfinished {
		return prooferr.Classify(fmt.Errorf("%w: legacy recovery alias is unfinished", queueprotocol.ErrPrivateSupervisorMigrationRequired), err)
	}
	if err := supervisor.StartPrivate(ctx, store.Root); err != nil {
		return migrationfault.Group(err, "prepare private inspection successor")
	}
	// Publish the private owner before preparing the routing edge. A crash then
	// reselects this exact generation rather than a later staged installation.
	if err := supervisor.EnsurePrivateSupervisorBindingWithLock(ctx, store.Root); err != nil {
		return err
	}
	if err := inspectiongroup.PrepareGroupMigration(ctx, store, legacy, successor); err != nil {
		return migrationfault.Group(err, "prepare inspection handoff")
	}
	if err := inspectiongroup.CompleteGroupMigration(ctx, store, legacy, successor); err != nil {
		return migrationfault.Group(err, "publish inspection handoff")
	}
	return nil
}
