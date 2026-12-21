package taskread

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
)

func TestTaskReadPrunedRequiresAPureRetirementCause(t *testing.T) {
	pruned := fmt.Errorf("%w: task %s", taskretirement.ErrTaskPruned, "id")
	got := Classify("evidence", pruned)
	if got.Code != TaskPruned || got.NextAction != "none" || !errors.Is(got, taskretirement.ErrTaskPruned) {
		t.Fatalf("pruned read = %+v", got)
	}
	joined := Classify("evidence", errors.Join(pruned, fmt.Errorf("%w: injected", task.ErrEvidenceFault)))
	if joined.Code == TaskPruned || joined.NextAction == "none" {
		t.Fatalf("pruned marker hid a joined fault: %+v", joined)
	}
}
