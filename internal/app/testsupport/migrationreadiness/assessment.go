package migrationreadiness

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicaltask"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rootstatus"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

// ConfirmEnded records one ended row and verifies task closure and migration authority separately.
func ConfirmEnded(t *testing.T, store *taskdir.Store, td *taskdir.TaskDir, record historicaltask.Evidence, statusPath string, client *pueue.Client) {
	t.Helper()
	historicalqueue.Ended(t, statusPath, record.Request, record.Receipt.NumericTaskID)
	snapshot, err := client.Snapshot(t.Context())
	if err != nil || len(snapshot.Jobs) != 1 || snapshot.Jobs[0].ID != record.Receipt.NumericTaskID || snapshot.Jobs[0].State != queueprotocol.StateEnded {
		t.Fatalf("original committed task has no exact ended queue row: snapshot=%+v err=%v", snapshot, err)
	}
	evidence, err := lifetimeread.LoadEvidence(t.Context(), td)
	if err != nil {
		t.Fatal(err)
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil || !closure.Closed() {
		t.Fatalf("committed callback fixture lifetime DATA is not closed: closure=%+v err=%v", closure, err)
	}
	observed, err := store.ReadTaskExecutionClosureContext(t.Context(), record.Request.TaskID)
	if err != nil || observed.Proof == nil {
		t.Fatalf("committed callback fixture closure DATA could not be read: observation=%+v err=%v", observed, err)
	}
	if err = migrationqueue.Authorize(t.Context(), store.Root, record.Predecessor, snapshot.Jobs); err != nil {
		t.Fatalf("canonical policy rejected committed predecessor task: %v", err)
	}
}

func RequireBlocked(t *testing.T, store *taskdir.Store, record historicaltask.Evidence, published supervisorref.SupervisorRef, jobs []queuestatus.Job) {
	t.Helper()
	before := rootstatus.Snapshot(t, store.Root)
	assessment, err := queuecleanup.New().AssessMaintenance(t.Context(), store, published, jobs)
	want := supervisormaintenance.MaintenanceBlocker{Kind: "task", TaskID: record.Request.TaskID, ReasonCode: "runtime_closure_unproven", NextAction: "human_review_task"}
	if !supervisormaintenance.MaintenanceBusy(err) || assessment.Readiness != "blocked" || assessment.ActiveWork != "none" || assessment.FirstBlocker == nil || *assessment.FirstBlocker != want {
		t.Fatalf("rowless ordinary task did not block maintenance: assessment=%+v blocker=%+v err=%v", assessment, assessment.FirstBlocker, err)
	}
	rootstatus.RequireUnchanged(t, store.Root, before)
}
