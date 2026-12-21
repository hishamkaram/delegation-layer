package retry

import (
	"os"
	"path/filepath"
	"testing"

	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/installationfixture"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestManagedRetryPreservesRecordedInstallationUntilAbsent(t *testing.T) {
	root := t.TempDir()
	recorded := filepath.Join(fixturepaths.CanonicalPath(t, t.TempDir()), "recorded-runner")
	installed := filepath.Join(fixturepaths.CanonicalPath(t, t.TempDir()), "delegate-run")
	installationfixture.SelectionExecutable(t, recorded)
	installationfixture.SelectionExecutable(t, installed)
	meta := &taskmeta.MetaRecord{RunnerExecutable: recorded, RunnerOwnership: taskmeta.RunnerOwnershipManaged}
	got, _, err := RefreshManagedRetryRunnerContext(t.Context(), supervisorconfig.AdmissionSelection{}, installed, root, nil, meta)
	if err != nil || got.Runner != recorded {
		t.Fatalf("recorded install=%q err=%v", got.Runner, err)
	}
	if err = os.Remove(recorded); err != nil {
		t.Fatal(err)
	}
	got, _, err = RefreshManagedRetryRunnerContext(t.Context(), supervisorconfig.AdmissionSelection{}, installed, root, nil, meta)
	if err != nil || got.Runner != installed {
		t.Fatalf("absent recorded install fallback=%q err=%v", got.Runner, err)
	}
}
