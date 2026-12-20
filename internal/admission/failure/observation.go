package failure

import (
	"time"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func WithInspectionFailureContext(err error, taskID string, deadline time.Time) error {
	if err == nil {
		return nil
	}
	state := "unknown"
	if !deadline.IsZero() {
		state = "open"
		if !time.Now().Before(deadline) {
			state = "expired"
		}
	}
	if prooferr.DecisionIs(err, inspectioncontract.ErrAdmissionExpired) {
		state = "expired"
	}
	return &InspectionFailureContextError{err: err, taskID: taskID, deadlineState: state}
}
