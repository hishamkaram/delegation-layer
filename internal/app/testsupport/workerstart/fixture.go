package workerstart

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionlaunch"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Fixture struct {
	Store                 *taskdir.Store
	Operation             *inspectionop.Operation
	LogPath               string
	SupervisorEnvironment []string
}

func New(t *testing.T, runnerOwnership string) *Fixture {
	t.Helper()
	return WithExitProof(t, runnerOwnership, "")
}

func WithExitProof(t *testing.T, runnerOwnership, workerExitProof string) *Fixture {
	t.Helper()
	store := inspectionfixture.NewInspectionStore(t)
	bound, logPath, _ := runtimefixture.NewUncertainGroupSupervisorWithConfig(t, store.RootID, supervisorroot.ConfigPath(store.Root))
	if closeErr := bound.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	worker := applaunch.Executable(t)
	workerSHA := strings.Repeat("b", 64) // historical executable identity DATA
	helper, err := filepath.EvalSymlinks("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	helperSHA := strings.Repeat("c", 64) // historical executable identity DATA
	operation, err := inspectionop.OpenOperation(store, inspectionfixture.NewInspectionRequest(t, store), inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1",
		DefinitionSHA256:   strings.Repeat("a", 64),
		HelperExecutable:   helper,
		HelperSHA256:       helperSHA,
		WorkerExecutable:   worker,
		WorkerSHA256:       workerSHA,
		RunnerOwnership:    runnerOwnership,
		WorkerExitProof:    workerExitProof,
		Supervisor:         bound.Binding(),
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err = inspectionlaunch.Validate(t.Context(), store.Root, operation, operation.Request().Binding, ""); err != nil {
		t.Fatalf("invalid inspection-worker startup fixture: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return &Fixture{
		Store:     store,
		Operation: operation,
		LogPath:   logPath,
		SupervisorEnvironment: append(os.Environ(),
			"FAKE_LOG="+logPath,
			"FAKE_STATUS="+filepath.Join(filepath.Dir(logPath), "status.json"),
		),
	}
}
