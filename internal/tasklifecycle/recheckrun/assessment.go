package recheckrun

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskrecheck "github.com/hishamkaram/delegation-layer/internal/task/recheck"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Recheck(td *taskdir.TaskDir, registry predicate.Registry) (result Reassessment, resultErr error) {
	// This inspection also reaches the response on ineligibility or a failed
	// interpreter lookup, before Recheck can prove its own locked source.
	inspection, err := td.InspectDurableContext(context.Background())
	result.Inspection = inspection
	if err != nil {
		return result, err
	}
	result.Stage = RecheckEligibility
	if inspection == nil || inspection.Outcome == nil || inspection.Publication != task.PublicationRejected || inspection.Outcome.Verdict != task.VerdictRejected {
		return result, taskrecheck.ErrRecheckNotRejected
	}
	result.Stage = RecheckInterpreter
	interpreter, err := registry.ResolveRecovery(inspection.Outcome.Predicate)
	if err != nil {
		return result, err
	}
	result.Stage = RecheckAssessment
	result.Assessment, err = td.Recheck(interpreter)
	return result, err
}
