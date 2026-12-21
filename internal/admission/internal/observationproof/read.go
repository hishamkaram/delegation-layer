package observationproof

import (
	"context"
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/journalfault"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// recordedInspectionFactsAfterObservation gives durable local proof one final
// bounded read after an external status command returns. A canceled status
// caller cannot prevent already-written proof from winning, and an absent
// proof cannot replace the original observation error with context.Canceled.
// Failed reads get no reread. The caller can retry after handling the failure.
func AfterObservation(ctx context.Context, operation *inspectionop.Operation, observed error) (json.RawMessage, bool, bool, error) {
	if journalfault.ReadFault(observed) {
		return nil, false, false, observed
	}
	recovery := ctx != nil && ctx.Err() != nil
	if recovery {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), supervisortimeout.InspectionStatusWatchdog)
		defer cancel()
	}
	facts, recorded, terminal, err := inspectionproof.RecordedInspectionFacts(ctx, operation)
	if recovery && (prooferr.DecisionIs(err, context.Canceled) || prooferr.DecisionIs(err, context.DeadlineExceeded)) && journalfault.WaitOnly(err) {
		return nil, recorded, false, nil
	}
	return facts, recorded, terminal, RetainPending(err, observed)
}
