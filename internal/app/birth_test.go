package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	probeprogram "github.com/hishamkaram/delegation-layer/internal/app/testsupport/probeinstall/program"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"

	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// failingOwnerRouting fails every owner preparation with one cause.
type failingOwnerRouting struct{ err error }

func (r failingOwnerRouting) EnsurePrivate(context.Context, *taskdir.Store, infralaunch.LaunchContext) (infradisposition.Disposition, error) {
	return infradisposition.Disposition{}, r.err
}

func (r failingOwnerRouting) RecoverSaved(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
	return infradisposition.Disposition{}, r.err
}

func (r failingOwnerRouting) PrepareContinuation(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
	return infradisposition.Disposition{}, r.err
}

func (r failingOwnerRouting) MigrateOwn(context.Context, *taskdir.Store, infralaunch.LaunchContext) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
	return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{}, r.err
}

// A cold ensure-owner whose relayed birth is unresolved reports the same
// structured supervisor failure as an existing root.
func TestColdEnsureOwnerReportsUnresolvedGUISessionBirth(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := root
	root = filepath.Join(base, "state")
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	rootID := store.RootID
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	client, daemon := filepath.Join(base, "installed", "pueue"), filepath.Join(base, "installed", "pueued")
	probeprogram.Pair(t, rootID, client, daemon)
	cause := fmt.Errorf("%w: %w", guisession.ErrUnresolved, context.DeadlineExceeded)
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), InitialSupervisorExecutable: client, ownerRouting: failingOwnerRouting{err: cause}, Environment: []string{}}
	deps = deps.withCapturedEnvironmentContext(t.Context()).normalized()
	result := supervisorBootstrapOwner(t.Context(), root, deps)
	control := result.response.SupervisorControl
	if result.code != 1 || control == nil || control.Action != "ensure-owner" ||
		control.ReasonCode != "gui_session_establishment_unresolved" || control.NextAction != "stop_and_report" {
		t.Fatalf("code %d control %+v err %v cause %v", result.code, control, result.err, errors.Unwrap(result.err))
	}
	if !errors.Is(result.err, guisession.ErrUnresolved) {
		t.Fatalf("public error lost its cause: %v", result.err)
	}
}
