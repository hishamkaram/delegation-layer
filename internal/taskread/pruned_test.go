package taskread

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestTaskReadPrunedRequiresAPureRetirementCause(t *testing.T) {
	pruned := fmt.Errorf("%w: task %s", task.ErrTaskPruned, "id")
	got := Classify("evidence", pruned)
	if got.Code != TaskPruned || got.NextAction != "none" || !errors.Is(got, task.ErrTaskPruned) {
		t.Fatalf("pruned read = %+v", got)
	}
	joined := Classify("evidence", errors.Join(pruned, fmt.Errorf("%w: injected", task.ErrEvidenceFault)))
	if joined.Code == TaskPruned || joined.NextAction == "none" {
		t.Fatalf("pruned marker hid a joined fault: %+v", joined)
	}
}
