package inspectionlaunch_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/workerfixture"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	supervisorrunnerrepair "github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"

	"github.com/hishamkaram/delegation-layer/internal/app/inspectionlaunch"

	testsupport "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestValidateInspectionWorkerExecutableRejectsWrongExecutable(t *testing.T) {
	_, operation := workerfixture.NewInspectionWorkerOperation(t, time.Unix(100, 0).UTC())
	binding := operation.Request().Binding
	if err := inspectionlaunch.ValidateExecutable(context.Background(), testsupport.CanonicalTempDir(t), operation, binding, filepath.Join(testsupport.CanonicalTempDir(t), "current-worker"), supervisorrunnerrepair.RunnerRepairTarget{}); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("wrong worker executable was accepted: %v", err)
	}
}

func TestValidateInspectionWorkerExecutableRequiresStateRunnerForUpgrade(t *testing.T) {
	t.Run("authorized selected installed runner", func(t *testing.T) {
		store, operation := workerfixture.NewInspectionWorkerOperationWithRunnerOwnership(t, time.Unix(100, 0).UTC(), metarecord.RunnerOwnershipManaged)
		source := applaunch.Executable(t)
		runner := source
		if err := operation.AuthorizeManagedWorkerUpgradeContext(context.Background()); err != nil {
			t.Fatal(err)
		}
		binding := operation.Request().Binding
		if err := inspectionlaunch.ValidateExecutable(context.Background(), store.Root, operation, binding, runner, applaunch.RunnerRepairTarget(t, runner)); err != nil {
			t.Fatalf("verified state-root worker upgrade was rejected: %v", err)
		}
	})

	t.Run("authorized but unselected installed runner", func(t *testing.T) {
		store, operation := workerfixture.NewInspectionWorkerOperationWithRunnerOwnership(t, time.Unix(100, 0).UTC(), metarecord.RunnerOwnershipManaged)
		runner := applaunch.Executable(t)
		if err := operation.AuthorizeManagedWorkerUpgradeContext(context.Background()); err != nil {
			t.Fatal(err)
		}
		binding := operation.Request().Binding
		if err := inspectionlaunch.ValidateExecutable(context.Background(), store.Root, operation, binding, runner, supervisorrunnerrepair.RunnerRepairTarget{}); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("authorized install runner was accepted for task upgrade: %v", err)
		}
	})
}

func TestValidateInspectionWorkerExecutableRejectsUnmanagedUpgradeMarker(t *testing.T) {
	for _, ownership := range []string{"", metarecord.RunnerOwnershipCustom} {
		name := map[string]string{"": "unknown", metarecord.RunnerOwnershipCustom: "custom"}[ownership]
		t.Run(name, func(t *testing.T) {
			store, operation := workerfixture.NewInspectionWorkerOperationWithRunnerOwnership(t, time.Unix(100, 0).UTC(), ownership)
			source := applaunch.Executable(t)
			runner := source
			control, err := store.OpenInspection(operation.Request().TaskID, false)
			if err != nil {
				t.Fatal(err)
			}
			_, err = control.Put("worker-upgrade.json", inspectioncontract.ManagedWorkerUpgradeRecord{
				SchemaVersion: task.SchemaVersion,
				RequestSHA256: operation.Digest(),
			})
			err = errors.Join(err, control.Close())
			if err != nil {
				t.Fatal(err)
			}
			binding := operation.Request().Binding
			if err = inspectionlaunch.ValidateExecutable(context.Background(), store.Root, operation, binding, runner, applaunch.RunnerRepairTarget(t, runner)); !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("state-root successor accepted unmanaged ownership %q: %v", ownership, err)
			}
		})
	}
}
