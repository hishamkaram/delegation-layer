package taskdir

import (
	"context"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/outcomebinding"
)

// ReadCommittedResultOutcomeContext uses the canonical publication/seal
// validators and cancellable streaming evidence checks, without an earlier
// uncancellable whole-payload inspection. Payload bytes are verified by Range.
func (r *ReadOnlyStore) ReadCommittedResultOutcomeContext(ctx context.Context, id string) (*taskoutcome.OutcomeRecord, error) {
	return r.readCommittedResultOutcomeContext(ctx, id, false)
}

// ReadOrdinaryCommittedResultOutcomeContext validates a committed ordinary task
// without granting unguarded access to connector tasks or their successors.
func (r *ReadOnlyStore) ReadOrdinaryCommittedResultOutcomeContext(ctx context.Context, id string) (*taskoutcome.OutcomeRecord, error) {
	return r.readCommittedResultOutcomeContext(ctx, id, true)
}

func (r *ReadOnlyStore) readCommittedResultOutcomeContext(ctx context.Context, id string, ordinaryOnly bool) (_ *taskoutcome.OutcomeRecord, resultErr error) {
	defer r.classifyTaskRead(ctx, id, &resultErr)
	if err := r.checkReadContext(ctx); err != nil {
		return nil, err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	td := &TaskDir{store: r.store, TaskID: id, Dir: filepath.Join(r.store.Root, "tasks", id)}
	request, meta, spec, metaHash, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return nil, err
	}
	if ordinaryOnly && (request.Origin != nil || request.ConnectorContext != nil) {
		return nil, task.ErrRequestConflict
	}
	var outcome taskoutcome.OutcomeRecord
	if err = r.store.readRecordContext(ctx, filepath.Join(td.Dir, "outcome.json"), &outcome); err != nil {
		return nil, err
	}
	if err = outcomebinding.Validate(&outcome, td.store.RootID, td.TaskID, meta, spec, metaHash); err != nil {
		return nil, err
	}
	if outcome.Verdict != task.VerdictCommitted {
		return nil, task.ErrRequestConflict
	}
	seal, err := td.readSealMetadata(ctx, meta.Predicate, spec, metaHash)
	if err != nil {
		return nil, err
	}
	if seal.ManifestSHA256 != outcome.EvidenceSHA256 {
		return nil, task.ErrEvidenceFault
	}
	_, evidence, err := td.rawManifestContext(ctx)
	if err != nil {
		return nil, err
	}
	if evidence != outcome.EvidenceSHA256 {
		return nil, task.ErrEvidenceFault
	}
	return &outcome, ctx.Err()
}
