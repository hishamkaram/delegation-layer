package workerfixture

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func NewInspectionWorkerOperation(t *testing.T, created time.Time) (*taskdir.Store, *inspectionop.Operation) {
	return NewInspectionWorkerOperationWithRunnerOwnership(t, created, "")
}

func NewInspectionWorkerOperationWithRunnerOwnership(t *testing.T, created time.Time, runnerOwnership string) (*taskdir.Store, *inspectionop.Operation) {
	return NewInspectionWorkerOperationWithExitProof(t, created, runnerOwnership, "")
}

func NewInspectionWorkerOperationWithExitProof(t *testing.T, created time.Time, runnerOwnership, workerExitProof string) (*taskdir.Store, *inspectionop.Operation) {
	t.Helper()
	return newInspectionWorkerOperation(t, created, runnerOwnership, workerExitProof, nil)
}

// NewSuccessorInspectionWorkerOperation opens a managed inspection of a
// prospective continuation of prior.
func NewSuccessorInspectionWorkerOperation(t *testing.T, created time.Time, prior taskspec.PriorSession) (*taskdir.Store, *inspectionop.Operation) {
	t.Helper()
	return newInspectionWorkerOperation(t, created, taskmeta.RunnerOwnershipManaged, "", &prior)
}

func newInspectionWorkerOperation(t *testing.T, created time.Time, runnerOwnership, workerExitProof string, prior *taskspec.PriorSession) (*taskdir.Store, *inspectionop.Operation) {
	t.Helper()
	stateRoot := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state")
	store, err := taskdir.InitStore(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        store.RootID,
		TaskID:        strings.Repeat("a", 32),
		Provider:      config.ProviderFixture,
		Mode:          config.ModeReadOnly,
		CanonicalCwd:  workspace,
		RequestedConfig: taskrequest.TaskConfig{
			Permission: config.ModeReadOnly,
			Budget:     "1m0s",
		},
		BudgetNanos:  int64(time.Minute),
		BriefSHA256:  taskdigest.ComputeSHA256([]byte("inspection brief")),
		BriefLength:  int64(len("inspection brief")),
		PriorSession: prior,
	}
	digest := strings.Repeat("0", 64)
	binding := inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1",
		DefinitionSHA256:   digest,
		HelperExecutable:   "/bin/sh",
		HelperSHA256:       digest,
		WorkerExecutable:   "/bin/sh",
		WorkerSHA256:       digest,
		RunnerOwnership:    runnerOwnership,
		WorkerExitProof:    workerExitProof,
		Supervisor: supervisorref.SupervisorRef{
			ClientExecutable:     "/bin/sh",
			ClientSHA256:         digest,
			ResolvedConfigSHA256: digest,
			Endpoint:             "/private/pueue.sock",
			ConfigPath:           filepath.Join(workspace, "pueue.yml"),
			ConfigDigest:         digest,
			ObservedVersion:      pueuefixture.FixtureVersion,
		},
	}
	operation, err := inspectionop.OpenOperation(store, request, binding, created)
	if err != nil {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store, operation
}
