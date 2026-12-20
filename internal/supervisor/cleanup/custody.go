package cleanup

import (
	"context"
	"errors"
	"fmt"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/cleanup"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ReleaseInspectionCustody releases the custody of each captured ended
// inspection whose canonical terminal evidence still validates. Its caller
// holds neither the generation lease nor queue identity, so it publishes no
// queue-derived observation: worker exits and workspace reconciliation stay in
// identity-protected preparation. A fault retains only its own row through the
// removal gate and is joined into the result; recorded outcomes never change.
func (c *Cleanup) ReleaseInspectionCustody(ctx context.Context, root string, supervisor supervisorref.SupervisorRef, jobs []queuestatus.Job) (resultErr error) {
	if ctx == nil {
		return context.Canceled
	}
	if c.custody == nil {
		return nil
	}
	store, err := taskdir.OpenStoreWithPredicatesContext(ctx, root, predicate.Default())
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	return c.releaseCandidatesCustody(ctx, store, supervisorgeneration.InspectionGroup(store.RootID, supervisor), jobs)
}

// releaseCandidatesCustody releases each unique ended inspection row of one
// capture, joining faults without stopping.
func (c *Cleanup) releaseCandidatesCustody(ctx context.Context, store *taskdir.Store, group grouprecord.GroupRequestRecord, jobs []queuestatus.Job) error {
	var faults []error
	for _, candidate := range endedInspectionRows(store.RootID, jobs) {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(faults, err)...)
		}
		if err := c.releaseEndedInspectionCustody(ctx, store, group, candidate.taskID, candidate.job); err != nil {
			// An unproven candidate is reported as itself, so the pass
			// excludes it before authorization.
			if fault := cleanup.UnprovenCandidate(candidate.job, err); fault != nil {
				faults = append(faults, fault)
				continue
			}
			faults = append(faults, fmt.Errorf("terminal inspection %s custody release: %w", candidate.taskID, err))
		}
	}
	return errors.Join(faults...)
}

func (c *Cleanup) releaseEndedInspectionCustody(ctx context.Context, store *taskdir.Store, group grouprecord.GroupRequestRecord, id string, job queuestatus.Job) (resultErr error) {
	operation, err := inspectionop.LoadOperationContext(ctx, store, id)
	if task.RecordAbsent(err) {
		// A workspace operation owns this auxiliary label and holds no
		// inspection custody.
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	err = validateLegacyEndedInspectionBinding(ctx, store, group, operation, id, job)
	if err == nil {
		err = c.inspection.ValidateLifetime(ctx, operation, id, job)
	}
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		// A failed proof is reported, so the pass excludes this row rather
		// than letting a later proof authorize its removal.
		return err
	}
	if err != nil {
		// Invalid evidence is not a custody fault. The removal authorizer
		// applies the same validators and retains this row by itself.
		return nil
	}
	return c.custody.PrepareVerifiedLifetime(ctx, operation)
}
