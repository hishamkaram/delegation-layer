package cleanupfixture

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func NewCleanupInspectionTestOperation(t *testing.T, reason inspectioncontract.ResultReason, succeeded bool) (*taskdir.Store, *inspectionop.Operation, queuestatus.Job) {
	t.Helper()
	return NewCleanupInspectionTestOperationWithOwnership(t, reason, succeeded, false, "")
}

func NewCleanupInspectionTestOperationWithOwnership(t *testing.T, reason inspectioncontract.ResultReason, succeeded, concurrent bool, ownership string) (*taskdir.Store, *inspectionop.Operation, queuestatus.Job) {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	digest := strings.Repeat("a", 64)
	supervisor := ContinuationSupervisorRef(store.Root, digest, "unix:"+filepath.Join(store.Root, ".supervisor", "run", "pueue.sock"))
	openedAt := time.Now().UTC()
	binding := inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1",
		DefinitionSHA256:   digest,
		HelperExecutable:   "/usr/bin/true",
		HelperSHA256:       digest,
		WorkerExecutable:   "/usr/bin/true",
		WorkerSHA256:       digest,
		RunnerOwnership:    ownership,
		Supervisor:         supervisor,
	}
	if ownership == taskmeta.RunnerOwnershipManaged {
		binding.WorkerExitProof = inspectioncontract.WorkerExitProofGuardianWaitV1
	}
	openOperation := inspectionop.OpenOperation
	if concurrent {
		binding.DefinitionRevision = providercontract.RuntimeInspectionRevision
		binding.CapabilitySHA256 = digest
		openOperation = inspectionop.OpenConcurrentOperation
	}
	operation, err := openOperation(store, request, binding, openedAt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	submission, err := operation.ClaimSubmission(openedAt.Add(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err = submission.ConsumeInspectionSubmission(); err != nil {
		t.Fatal(err)
	}
	const workerID = int64(7)
	if err = operation.RecordReceiptContext(t.Context(), workerID); err != nil {
		t.Fatal(err)
	}
	start, err := operation.ClaimStart(openedAt.Add(2 * time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	var facts []byte
	if reason == inspectioncontract.ResultEligible {
		facts = []byte(`{"eligible":true}`)
	}
	if err = operation.Complete(reason, facts, openedAt.Add(3*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	label := (queueprotocol.InspectionIdentity{RootID: store.RootID, TaskID: request.TaskID}).Label()
	return store, operation, queuestatus.Job{
		ID: workerID, Label: &label, Group: operation.Request().Group,
		State: queueprotocol.StateEnded, Succeeded: succeeded,
	}
}

func NewTerminalInspectionCleanupOperation(t *testing.T, store *taskdir.Store, supervisor *pueue.Client, reason inspectioncontract.ResultReason, succeeded bool) (*inspectionop.Operation, queuestatus.Job) {
	return NewTerminalInspectionCleanupOperationForTask(t, store, supervisor, reason, succeeded, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", 7)
}

func NewTerminalInspectionCleanupOperationForTask(t *testing.T, store *taskdir.Store, supervisor *pueue.Client, reason inspectioncontract.ResultReason, succeeded bool, taskID string, jobID int64) (*inspectionop.Operation, queuestatus.Job) {
	t.Helper()
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	request.TaskID = taskID
	openedAt := time.Now().UTC()
	digest := strings.Repeat("a", 64)
	operation, err := inspectionop.OpenOperation(store, request, inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1", DefinitionSHA256: digest,
		HelperExecutable: "/usr/bin/true", HelperSHA256: digest,
		WorkerExecutable: "/usr/bin/true", WorkerSHA256: digest,
		Supervisor: supervisor.Binding(),
	}, openedAt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	submission, err := operation.ClaimSubmission(openedAt.Add(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err = submission.ConsumeInspectionSubmission(); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceiptContext(t.Context(), jobID); err != nil {
		t.Fatal(err)
	}
	start, err := operation.ClaimStart(openedAt.Add(2 * time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	var facts []byte
	if reason == inspectioncontract.ResultEligible {
		facts = []byte(`{"eligible":true}`)
	}
	if err = operation.Complete(reason, facts, openedAt.Add(3*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	identity := operation.Request().SupervisorIdentity()
	label := identity.Label()
	job := queuestatus.Job{ID: jobID, Label: &label, Group: identity.Group(), State: queueprotocol.StateEnded, Succeeded: succeeded}
	status, err := json.Marshal(map[string]any{
		"tasks": map[string]any{strconv.FormatInt(jobID, 10): map[string]any{
			"id": jobID, "created_at": "2026-10-10T00:00:00Z", "original_command": "inspection-worker", "command": "inspection-worker",
			"path": "/tmp", "envs": map[string]string{}, "group": job.Group, "dependencies": []int64{}, "priority": 0,
			"label": label, "status": CleanupTestTerminalState(succeeded),
		}},
		"groups": map[string]any{job.Group: map[string]any{"status": "Running", "parallel_tasks": 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(store.Root, ".supervisor", "cleanup-status.json"), status, 0o600); err != nil {
		t.Fatal(err)
	}
	return operation, job
}

func CleanupTestTerminalState(succeeded bool) map[string]any {
	result := "Killed"
	if succeeded {
		result = "Success"
	}
	return map[string]any{"Done": map[string]any{
		"enqueued_at": "2026-10-10T00:00:00Z", "start": "2026-10-10T00:00:00Z", "end": "2026-10-10T00:00:00Z", "result": result,
	}}
}

func AssertCleanupInspectionTestProof(t *testing.T, operation *inspectionop.Operation, succeeded bool) {
	t.Helper()
	proof, proofErr := operation.ReadProofContext(t.Context())
	if !succeeded {
		if !prooferr.DecisionIs(proofErr, task.ErrEvidenceFault) {
			t.Fatalf("failed worker was promoted to eligible admission proof: proof=%s err=%v", proof, proofErr)
		}
		return
	}
	if proofErr != nil || string(proof) != "{\"eligible\":true}\n" {
		t.Fatalf("successful worker lacks canonical admission proof: proof=%s err=%v", proof, proofErr)
	}
}
