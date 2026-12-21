package capture

import (
	"errors"
	"path/filepath"
	"testing"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementtest"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	wstaskuse "github.com/hishamkaram/delegation-layer/internal/workspaces/taskuse"
)

// lifetimeBarrierFault fails the barrier of one directory.
type lifetimeBarrierFault struct {
	faultfixture.BaseFaultInjector
	target string
}

func (f *lifetimeBarrierFault) OnDirBarrier(path string) error {
	if path == f.target {
		return errors.New("injected lifetime directory barrier failure")
	}
	return nil
}

// Capture treats a provider use as closed only on a closure proven durable:
// a closure whose barrier fails is uncertain, and it is accepted once the
// barrier succeeds.
func TestCaptureProvesProviderClosureBeforeTreatingUseClosed(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, false)
	retirementtest.CloseLifetime(t, td, lifetimerecord.LifetimeTerminationBudget)
	bound, err := wstaskuse.TaskSubject(*request)
	if err != nil {
		t.Fatal(err)
	}
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: td.TaskID, SHA256: bound.SHA256}

	store.SetFaultInjector(&lifetimeBarrierFault{target: filepath.Join(td.Dir, "lifetime")})
	err = workspaceProviderUseClosed(t.Context(), store, subject)
	store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("provider use over an unproven closure = %v, want uncertain durability", err)
	}
	if err = workspaceProviderUseClosed(t.Context(), store, subject); err != nil {
		t.Fatalf("provider use over a durable closure = %v, want closed", err)
	}
}
