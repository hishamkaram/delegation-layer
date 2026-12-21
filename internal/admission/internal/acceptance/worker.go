package acceptance

import (
	"context"
	"encoding/json"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/journalfault"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
)

func acceptInspectionObservation(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, identity *queueprotocol.InspectionIdentity, job queuestatus.Job) (json.RawMessage, bool, error) {
	if err := inspectionqueue.RequireInspectionReceipt(ctx, operation, job.ID); err != nil {
		return nil, false, err
	}
	id := job.ID
	identity.NumericTaskID = &id
	if facts, _, terminal, err := inspectionproof.RecordedInspectionFacts(ctx, operation); terminal || err != nil {
		return facts, terminal, err
	}
	if job.State != queueprotocol.StateEnded {
		return nil, false, nil
	}
	if operation.Request().Binding.WorkerExitProof == inspectioncontract.WorkerExitProofGuardianWaitV1 {
		// Pueue reports the guardian process, not the exact inspection child.
		// Managed exit authority is published only by the guardian after Wait.
		return nil, false, nil
	}
	recorded, recordErr := operation.ObserveWorkerExitContext(ctx, job.ID, job.Succeeded)
	if !recorded {
		return nil, false, journalfault.MarkRead(recordErr)
	}
	if recordErr != nil {
		// The observation committed; the orphaned stage is diagnostic.
		return nil, true, recordErr
	}
	if !job.Succeeded {
		return nil, true, admissionfailure.ErrInspectionWorkerUnavailable
	}
	facts, _, terminal, err := inspectionproof.RecordedInspectionFacts(ctx, operation)
	return facts, terminal, err
}
