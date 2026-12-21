package pollfixture

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func NewInspectionPollTestOperation(t *testing.T, store *taskdir.Store, client *pueue.Client) *inspectionop.Operation {
	return NewInspectionPollTestOperationAt(t, store, client, time.Now().UTC())
}

func NewInspectionPollTestOperationAt(t *testing.T, store *taskdir.Store, client *pueue.Client, createdAt time.Time) *inspectionop.Operation {
	return NewInspectionPollTestOperationAtWithOwnership(t, store, client, createdAt, "")
}

func NewInspectionPollTestOperationAtWithOwnership(t *testing.T, store *taskdir.Store, client *pueue.Client, createdAt time.Time, ownership string) *inspectionop.Operation {
	t.Helper()
	digest := strings.Repeat("a", 64)
	workerExitProof := ""
	if ownership == taskmeta.RunnerOwnershipManaged {
		workerExitProof = inspectioncontract.WorkerExitProofGuardianWaitV1
	}
	operation, openErr := inspectionop.OpenOperation(store, supervisorfixtureinspection.NewInspectionRequest(t, store), inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1", DefinitionSHA256: digest,
		HelperExecutable: "/usr/bin/true", HelperSHA256: digest,
		WorkerExecutable: "/usr/bin/true", WorkerSHA256: digest,
		RunnerOwnership: ownership, WorkerExitProof: workerExitProof,
		Supervisor: client.Binding(),
	}, createdAt)
	if openErr != nil {
		t.Fatal(openErr)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return operation
}

func CompleteInspectionPollTestLifetime(t *testing.T, operation *inspectionop.Operation, cause string) {
	t.Helper()
	const bootID = "inspection-poll-boot"
	_, err := operation.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "inspection-poll-process-group",
		BootID:    bootID,
		Deadline:  operation.Deadline(),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = operation.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "inspection-poll-process-group",
		BootID:    bootID,
		Deadline:  operation.Deadline(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if operation.Request().Binding.WorkerExitProof == inspectioncontract.WorkerExitProofGuardianWaitV1 {
		worker, workerErr := operation.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{
			PID: 307, ProcessStart: "inspection-poll-worker", BootID: bootID,
		})
		if workerErr != nil {
			t.Fatal(workerErr)
		}
		workerBytes, marshalErr := controlrecord.MarshalCanonical(worker)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		result, _, resultErr := operation.ReadCompletedContext(t.Context())
		if resultErr != nil {
			t.Fatal(resultErr)
		}
		waitResult := lifetimerecord.LifetimeWorkerWaitSuccess
		exitCode := 0
		if result.Reason != inspectioncontract.ResultEligible {
			waitResult = lifetimerecord.LifetimeWorkerWaitExitError
			exitCode = 1
		}
		if _, waitErr := operation.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
			WorkerSHA256: taskdigest.ComputeSHA256(workerBytes),
			ChildPID:     worker.PID,
			Result:       waitResult,
			ExitCode:     &exitCode,
			ObservedAt:   time.Now().UTC(),
		}); waitErr != nil {
			t.Fatal(waitErr)
		}
	}
	if _, err = operation.RecordLifetimeTermination(cause); err != nil {
		t.Fatal(err)
	}
}

func WriteInspectionPollTestStatus(t *testing.T, path string, operation *inspectionop.Operation, failed bool) {
	t.Helper()
	state := map[string]any{"Running": map[string]any{"enqueued_at": InspectionPollStamp, "start": InspectionPollStamp}}
	if failed {
		state = map[string]any{"Done": map[string]any{"enqueued_at": InspectionPollStamp, "start": InspectionPollStamp, "end": InspectionPollStamp, "result": "Killed"}}
	}
	WriteInspectionPollTestState(t, path, operation, state)
}

const InspectionPollStamp = "2026-10-09T00:00:00Z"

func WriteInspectionPollTestState(t *testing.T, path string, operation *inspectionop.Operation, state map[string]any) {
	t.Helper()
	identity := operation.Request().SupervisorIdentity()
	data, marshalErr := json.Marshal(map[string]any{
		"tasks": map[string]any{"7": map[string]any{
			"id": 7, "created_at": InspectionPollStamp, "original_command": "inspection-worker", "command": "inspection-worker",
			"path": "/tmp", "envs": map[string]string{}, "group": identity.Group(),
			"dependencies": []int64{}, "priority": 0, "label": identity.Label(), "status": state,
		}},
		"groups": map[string]any{identity.Group(): map[string]any{"status": "Running", "parallel_tasks": 1}},
	})
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	if writeErr := os.WriteFile(path, data, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
}
