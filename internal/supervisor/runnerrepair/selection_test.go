package runnerrepair

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	installrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/installationfixture"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestResolveRunnerAcceptsInstalledAliasAndPinsResolvedSelection(t *testing.T) {
	directory := fixturepaths.CanonicalPath(t, t.TempDir())
	real := filepath.Join(directory, "installed-worker")
	alias := filepath.Join(directory, "delegate-run")
	installationfixture.SelectionExecutable(t, real)
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	selected, err := installrunner.ResolveRunner(alias, "")
	if err != nil || selected != real {
		t.Fatalf("installed alias selection=%q err=%v", selected, err)
	}
	target, err := PlanQueuedRunnerRepairTarget(alias)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(directory, "replacement-worker")
	installationfixture.SelectionExecutable(t, other)
	if err = os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(other, alias); err != nil {
		t.Fatal(err)
	}
	if err = target.ValidateExecutable(other); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("accepted target retargeted via alias: %v", err)
	}
	if err = target.ValidateExecutable(real); err != nil {
		t.Fatalf("original selected installed path lost: %v", err)
	}
}
