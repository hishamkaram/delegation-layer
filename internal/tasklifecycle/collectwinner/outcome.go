package collectwinner

import (
	"errors"

	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectionwait"
)

func CollectionInspectionOutcome(inspection *taskfacts.TaskInspection, collectErr, inspectErr, descriptorErr error) (*taskoutcome.OutcomeRecord, error, bool) {
	if inspection == nil || !inspection.Terminal() || inspection.Outcome == nil {
		return nil, nil, false
	}
	if collectionwait.PendingOnly(collectErr) {
		collectErr = nil
	}
	return inspection.Outcome, errors.Join(collectErr, inspectErr, descriptorErr), true
}
