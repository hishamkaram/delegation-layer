package acceptance

import (
	"context"
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionlifetime"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	inspectionmaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/queuemaintenance/inspection"
)

func Completed(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, observation queueobservation.InspectionObservation) (facts json.RawMessage, terminal bool, resultErr error) {
	defer func() {
		if terminal {
			_ = inspectionmaintenance.RequestInspectionQueueMaintenance(ctx, supervisor, observation)
		}
	}()
	if facts, _, terminal, err := inspectionproof.RecordedInspectionFacts(ctx, operation); terminal || err != nil {
		return facts, terminal, err
	}
	if !observation.Matched {
		return nil, false, nil
	}
	if observation.Job.State != queueprotocol.StateEnded {
		identity := observation.Identity
		return acceptInspectionObservation(ctx, operation, supervisor, &identity, observation.Job)
	}
	if !observation.Job.Succeeded {
		identity := observation.Identity
		return acceptInspectionObservation(ctx, operation, supervisor, &identity, observation.Job)
	}
	ready, err := inspectionlifetime.TimelyCompletion(ctx, operation)
	if err != nil || !ready {
		return nil, false, err
	}
	identity := observation.Identity
	return acceptInspectionObservation(ctx, operation, supervisor, &identity, observation.Job)
}
