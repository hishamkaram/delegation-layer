package runnerrepair

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/installationfixture"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestRunnerRepairTargetUsesInstalledPathAndRejectsOtherSelections(t *testing.T) {
	path := filepath.Join(fixturepaths.CanonicalPath(t, t.TempDir()), "delegate-run")
	installationfixture.SelectionExecutable(t, path)
	target, err := PlanQueuedRunnerRepairTarget(path)
	if err != nil {
		t.Fatal(err)
	}
	if target.executable != path {
		t.Fatalf("selected path=%q, want installed %q", target.executable, path)
	}
	if err = target.ValidateExecutable(path); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "delegate-run")
	installationfixture.SelectionExecutable(t, other)
	if err = target.ValidateExecutable(other); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("different role accepted: %v", err)
	}
	if err = (RunnerRepairTarget{}).ValidateExecutable(path); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("zero target accepted: %v", err)
	}
	if err = os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = target.ValidateExecutable(path); err == nil {
		t.Fatal("unexecutable installed path accepted")
	}
}
