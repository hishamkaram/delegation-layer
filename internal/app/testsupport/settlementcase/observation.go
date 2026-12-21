package settlementcase

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func Confirm(t *testing.T, td *taskdir.TaskDir) *taskdisposition.OperatorDispositionRecord {
	t.Helper()
	receipt, err := td.ReadSupervisorReceipt()
	Require(t, err)
	queue := taskdisposition.OperatorDispositionQueue{NumericTaskID: receipt.NumericTaskID, Label: receipt.Label, Ended: true}
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	Require(t, err)
	record, err := td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	Require(t, err)
	return record
}

func Observed(t *testing.T) (*taskdir.Store, *taskdir.TaskDir) {
	t.Helper()
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	PrepareAdmission(t, td)
	RecordLifetime(t, td, nil)
	Confirm(t, td)
	return store, td
}

func Require(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
