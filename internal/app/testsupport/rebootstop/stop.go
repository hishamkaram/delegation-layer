package rebootstop

import (
	"testing"
	"time"

	stopfacts "github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Record(t *testing.T, td *taskdir.TaskDir, id, cause string) {
	t.Helper()
	Request(t, td, id, cause)
	if cause == "budget" {
		BudgetObservation(t, td, id)
	}
}

// Request records only the consumed stop request. A budget
// request carries its deadline but no supervisor reply or observation.
func Request(t *testing.T, td *taskdir.TaskDir, id, cause string) {
	t.Helper()
	deadline := time.Time{}
	if cause == "budget" {
		deadline = time.Now().Add(time.Minute)
	}
	permit, err := td.PrepareStop(id, cause, deadline)
	if err != nil {
		t.Fatalf("prepare %s stop: %v", cause, err)
	}
	if err = permit.Consume(); err != nil {
		t.Fatalf("consume %s stop: %v", cause, err)
	}
	if err = permit.Release(); err != nil {
		t.Fatalf("release %s stop: %v", cause, err)
	}
}

// BudgetObservation adds the derived terminated-stop annotation a
// supervisor status pass writes for an existing budget request.
func BudgetObservation(t *testing.T, td *taskdir.TaskDir, id string) {
	t.Helper()
	receipt, err := td.ReadSupervisorReceipt()
	if err != nil {
		t.Fatal(err)
	}
	numeric := receipt.NumericTaskID
	if err = td.RecordStopReplyContext(t.Context(), id, stopfacts.StopReplyFacts{NumericTaskID: numeric, Action: "kill", Acknowledged: true}); err != nil {
		t.Fatalf("record budget stop reply: %v", err)
	}
	if err = td.RecordStopObservationContext(t.Context(), id, stopfacts.StopObservationFacts{NumericTaskID: numeric, State: "ended", Terminated: true}); err != nil {
		t.Fatalf("record budget stop observation: %v", err)
	}
}
