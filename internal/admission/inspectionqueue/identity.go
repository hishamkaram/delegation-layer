package inspectionqueue

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/journalfault"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func InspectionIdentityContext(ctx context.Context, operation *inspectionop.Operation) (queueprotocol.InspectionIdentity, error) {
	record := operation.Request()
	identity := record.SupervisorIdentity()
	receipt, err := operation.ReceiptContext(ctx)
	if task.RecordAbsent(err) {
		return identity, nil
	}
	if err != nil {
		return identity, journalfault.MarkRead(err)
	}
	identity.NumericTaskID = receipt.NumericTaskID
	return identity, nil
}
