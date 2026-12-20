package schedulequery

import (
	"context"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// scheduleTaskEvidence projects the occurrence task's current local evidence.
// A retired task projects only its retirement; partial evidence is a fault.
func scheduleTaskEvidence(ctx context.Context, evidence *taskdir.ReadOnlyStore, id string) (scheduleview.ExecutionEvidenceResponse, error) {
	facts, err := evidence.ReadTaskEvidence(ctx, id)
	pruned := taskretirement.PrunedOnly(err)
	if err != nil && !pruned {
		if facts.Exists && !prooferr.ContextInterruptionOnly(err) {
			err = prooferr.Classify(task.ErrEvidenceFault, err)
		}
		return scheduleview.ExecutionEvidenceResponse{}, err
	}
	projection, err := scheduleview.ExecutionEvidence(facts)
	if err != nil {
		return scheduleview.ExecutionEvidenceResponse{}, err
	}
	if pruned {
		// Retention removed the task's records; only its retirement remains.
		// Retirement required proven closure, so the record names it.
		record, err := evidence.ReadTaskRetirementContext(ctx, id)
		if err != nil {
			if !prooferr.ContextInterruptionOnly(err) {
				err = prooferr.Classify(task.ErrEvidenceFault, err)
			}
			return scheduleview.ExecutionEvidenceResponse{}, err
		}
		if record == nil {
			return scheduleview.ExecutionEvidenceResponse{}, fmt.Errorf("%w: retirement record of pruned task %s vanished", task.ErrEvidenceFault, id)
		}
		projection.Provenance, projection.TaskPresence = "retirement_record", "pruned"
		projection.Closure = scheduleview.ExecutionClosure{Kind: record.ClosureKind, Closed: true}
	}
	return projection, nil
}

func scheduleExecutionNextAction(evidence scheduleview.ExecutionEvidenceResponse) string {
	if evidence.TaskPresence == "pruned" {
		return "none"
	}
	if evidence.Publication == task.PublicationPending.String() {
		return "collect_task"
	}
	if evidence.Publication == task.PublicationCommitted.String() || evidence.Publication == task.PublicationRejected.String() {
		return "none"
	}
	return "inspect_task"
}
