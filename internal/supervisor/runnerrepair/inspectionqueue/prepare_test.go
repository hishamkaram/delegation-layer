package inspectionqueue

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	fixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	fixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestValidateInspectionRunnerKeepsRecordedPath(t *testing.T) {
	store := fixtureinspection.NewInspectionStore(t)
	request := fixtureinspection.NewInspectionRequest(t, store)
	runner := filepath.Join(t.TempDir(), "recorded-worker")
	operation, err := inspectionop.OpenOperation(store, request, inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1", DefinitionSHA256: strings.Repeat("a", 64),
		HelperExecutable: "/historical/helper", HelperSHA256: strings.Repeat("b", 64),
		WorkerExecutable: runner, WorkerSHA256: strings.Repeat("c", 64),
		Supervisor: fixturegeneration.GenerationBinding(store.Root, "historical operation data"),
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = ValidateInspectionRunner(operation, runner); err != nil {
		t.Fatalf("recorded worker required executable contents: %v", err)
	}
	if err = ValidateInspectionRunner(operation, filepath.Join(t.TempDir(), "other-worker")); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("different worker accepted: %v", err)
	}
}
