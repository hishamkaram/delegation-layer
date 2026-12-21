package outcome

import (
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
)

type Result struct {
	Outcome      *taskoutcome.OutcomeRecord
	CleanupError error
	ReceiptError error
	StopError    error
	Error        error
}
