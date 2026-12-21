package testsupport

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionresult"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// FailingProofs fails every directory proof while armed.
type FailingProofs struct {
	faultfixture.BaseFaultInjector
	Calls int
}

func (f *FailingProofs) OnDirBarrier(string) error {
	f.Calls++
	return errors.New("injected budget stop proof failure")
}

func RequireNoCompletion(t *testing.T, store *taskdir.Store, taskID string) {
	t.Helper()
	for _, name := range []string{"result.json", "completion.json"} {
		if _, err := os.Stat(filepath.Join(store.Root, "inspections", taskID, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unproven run published %s: %v", name, err)
		}
	}
}

func RequireUnprovenStage(t *testing.T, err error, stage string) {
	t.Helper()
	if inspectionresult.Stage(err, "") != stage || !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, admissionfailure.ErrInspectionWorkerUnavailable) {
		t.Fatalf("worker failure = %v, want stage %s classified as uncertain durability", err, stage)
	}
}
