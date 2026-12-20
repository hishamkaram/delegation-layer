package app

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

func TestCancelPreparedTaskNeedsNoSupervisorOrNativeFacts(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	// The fixture's supervisor executable does not exist. A successful cancel
	// therefore proves this unsubmitted path never needed a supervisor client.
	result := cancel(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: request.TaskID}}, Dependencies{})
	if result.code != 0 || result.response.Stop == nil {
		t.Fatalf("prepared cancellation: code=%d response=%+v", result.code, result.response)
	}
	stop := result.response.Stop
	if stop.NumericTaskID != nil || stop.Action != "not-launched" || !stop.Terminated {
		t.Fatalf("unsubmitted cancellation fabricated queue activity: %+v", stop)
	}
	if result.response.Outcome != nil {
		t.Fatal("unsubmitted cancellation fabricated a provider outcome")
	}
	records, err := td.ReadStopRecords()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Request == nil || records[0].Request.Cause != "user" || records[0].Observation != nil {
		t.Fatalf("incorrect durable cancellation evidence: %+v", records)
	}
	assertTaskHasNoNativeLifetimeEvidence(t, td)
}

func TestCancelSubmittedTaskWithoutReceiptNeedsNoSupervisor(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	// Submission has committed but no numeric receipt has been published.
	// The nonexistent saved supervisor binary must never be invoked to cancel.
	result := cancel(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: request.TaskID}}, Dependencies{})
	if result.code != 0 || result.response.Stop == nil || !result.response.Stop.Requested || result.response.Stop.NumericTaskID != nil {
		t.Fatalf("receipt-less cancellation tried to control a supervisor row: %+v", result)
	}
	if result.response.Outcome != nil {
		t.Fatal("receipt-less cancellation fabricated provider publication")
	}
	assertTaskHasNoNativeLifetimeEvidence(t, td)
}

func assertTaskHasNoNativeLifetimeEvidence(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	evidence, err := lifetimeread.LoadEvidence(t.Context(), td)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Intent != nil || evidence.Registration != nil || evidence.WorkerWait != nil || evidence.Termination != nil {
		t.Fatal("cancellation fabricated native lifetime evidence")
	}
}
