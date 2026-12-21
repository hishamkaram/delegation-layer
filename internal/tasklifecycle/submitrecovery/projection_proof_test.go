package submitrecovery_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submitrecovery"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskstatus"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/prooffixture"
)

// submittedFakeSupervisorTask returns a submitted task bound to a fake
// supervisor reporting row 7 in rowStatus, with its supervisor options and
// command log.
func submittedFakeSupervisorTask(t *testing.T, rowStatus string) (*taskdir.Store, *taskdir.TaskDir, *taskspec.TaskRecord, superroute.SupervisorOptions, string) {
	t.Helper()
	store, template, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, template) })
	td, req, client, options, commandLog := rowfixture.BoundTask(t, store, template, rowStatus)
	permit, err := td.PrepareSubmission(client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	return store, td, req, superroute.SupervisorOptions{Options: options}, commandLog
}

// requireNoQueueProjection requires an observation beside a failed proof to
// carry no row identity, liveness, stops or admission.
func requireNoQueueProjection(t *testing.T, observed projected.Observation, err error, what string) {
	t.Helper()
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("%s = %v, want uncertain durability", what, err)
	}
	if observed.Supervisor != nil || observed.LivenessObserved || observed.Liveness != task.LivenessUndetermined || observed.StopsRead || observed.Admission == task.AdmissionAdmitted {
		t.Fatalf("%s projected supervisor %+v, liveness %v (observed %t), stops read %t, admission %v beside the uncertainty",
			what, observed.Supervisor, observed.Liveness, observed.LivenessObserved, observed.StopsRead, observed.Admission)
	}
}

// A stashed row whose recovery fails its receipt proof establishes nothing:
// status and submission reconciliation report no row, liveness or stops, so
// the stashed row is never shown running.
func TestUnprovenStashedRecoveryProjectsNoRowOrLiveness(t *testing.T) {
	store, td, req, options, commandLog := submittedFakeSupervisorTask(t, rowfixture.Stashed)
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	submit, err := td.ReadSubmission()
	if err != nil {
		t.Fatal(err)
	}
	fault := prooffixture.Refuse("supervisor.ref.json")
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })

	status, err := taskstatus.StatusContext(t.Context(), store, td, options, "", commonprovider.Catalog{})
	requireNoQueueProjection(t, status.Observation, err, "status over an unproven recovery")
	submitted := submitrecovery.ReconcileSubmittedContext(t.Context(), store.Root, td, req, meta, submit, options)
	requireNoQueueProjection(t, submitted.Observation, submitted.Err(), "reconciliation over an unproven recovery")
	if fault.Refused() == 0 || rowfixture.CommandCount(t, commandLog, "enqueue") != 0 {
		t.Fatalf("unproven recovery refused %d proofs and enqueued %d rows", fault.Refused(), rowfixture.CommandCount(t, commandLog, "enqueue"))
	}
}

// A queued or running row is projected only after its receipt proves: a
// failed later receipt proof leaves no row or liveness behind.
func TestUnprovenReceiptOfARunningRowProjectsNoRowOrLiveness(t *testing.T) {
	store, td, req, options, commandLog := submittedFakeSupervisorTask(t, rowfixture.Stashed)
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	submit, err := td.ReadSubmission()
	if err != nil {
		t.Fatal(err)
	}
	fault := prooffixture.Refuse("supervisor.ref.json")
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	// The stashed recovery links its receipt and fails the proof; the row
	// then runs, as if another recovery had enqueued it.
	if result := submitrecovery.ReconcileSubmittedContext(t.Context(), store.Root, td, req, meta, submit, options); !errors.Is(result.Err(), prooferr.ErrUncertainDurability) {
		t.Fatalf("seeding an unproven receipt = %v", result.Err())
	}
	if _, err = td.ReadSupervisorReceipt(); err != nil {
		t.Fatalf("the unproven receipt is not visible: %v", err)
	}
	setFakeSupervisorRowStatus(t, commandLog, `{"Running":{"enqueued_at":"2026-09-13T20:00:00Z","start":"2026-09-13T20:00:01Z"}}`)

	submitted := submitrecovery.ReconcileSubmittedContext(t.Context(), store.Root, td, req, meta, submit, options)
	requireNoQueueProjection(t, submitted.Observation, submitted.Err(), "reconciliation of a running row over an unproven receipt")

	fault.Disarm()
	submitted = submitrecovery.ReconcileSubmittedContext(t.Context(), store.Root, td, req, meta, submit, options)
	if submitted.Err() != nil || submitted.Admission != task.AdmissionAdmitted || submitted.Liveness != task.LivenessRunning || submitted.Supervisor == nil {
		t.Fatalf("reconciliation over a proven receipt = %+v, %v", submitted.Observation, submitted.Err())
	}
}

// setFakeSupervisorRowStatus replaces the status of row 7 reported by the
// fake supervisor whose command log is commandLog.
func setFakeSupervisorRowStatus(t *testing.T, commandLog, rowStatus string) {
	t.Helper()
	path := filepath.Join(filepath.Dir(commandLog), "status.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var status map[string]map[string]map[string]json.RawMessage
	if err = json.Unmarshal(data, &status); err != nil {
		t.Fatal(err)
	}
	status["tasks"]["7"]["status"] = json.RawMessage(rowStatus)
	rowfixture.WriteJSON(t, path, status)
}
