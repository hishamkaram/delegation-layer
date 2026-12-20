package runner

import (
	"errors"
	"path/filepath"
	"testing"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/installationfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestManagedRunnerSuccessorRequiresSelectedRoleAndRecordedOwnership(t *testing.T) {
	original := filepath.Join(t.TempDir(), "recorded-runner")
	selected := filepath.Join(fixturepaths.CanonicalPath(t, t.TempDir()), "delegate-run")
	installationfixture.SelectionExecutable(t, selected)
	target, err := runnerrepair.PlanQueuedRunnerRepairTarget(selected)
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateManagedOrdinaryRunnerExecutable(original, original, taskmeta.RunnerOwnershipManaged, runnerrepair.RunnerRepairTarget{}); err != nil {
		t.Fatalf("native-owned recorded image rejected: %v", err)
	}
	if err = ValidateManagedOrdinaryRunnerExecutable(original, selected, taskmeta.RunnerOwnershipManaged, target); err != nil {
		t.Fatal(err)
	}
	if err = ValidateManagedOrdinaryRunnerExecutable(original, selected, taskmeta.RunnerOwnershipManaged, runnerrepair.RunnerRepairTarget{}); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unselected managed successor accepted: %v", err)
	}
	binding := inspectioncontract.Binding{WorkerExecutable: original, RunnerOwnership: taskmeta.RunnerOwnershipManaged}
	if err = ValidateProviderRunnerExecutable("", binding, taskmeta.RunnerOwnershipManaged, selected, target); err != nil {
		t.Fatal(err)
	}
	binding.RunnerOwnership = taskmeta.RunnerOwnershipCustom
	if err = ValidateProviderRunnerExecutable("", binding, taskmeta.RunnerOwnershipManaged, selected, target); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("custom worker successor accepted: %v", err)
	}
	binding.RunnerOwnership = taskmeta.RunnerOwnershipManaged
	if err = ValidateProviderRunnerExecutable("", binding, taskmeta.RunnerOwnershipCustom, selected, target); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("custom task successor accepted: %v", err)
	}
}
