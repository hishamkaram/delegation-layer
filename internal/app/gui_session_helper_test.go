package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestGUISessionHelperFailureReasonClassifiesHelperBoundary(t *testing.T) {
	unreadable := fmt.Errorf("%w: %w", infrastructure.ErrForwardedStateUnreadable, errors.New("permission denied"))
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"unreadable target":          {unreadable, string(infrastructure.PreparationReasonStateUnreadable)},
		"deadline while reading":     {fmt.Errorf("%w: %w", infrastructure.ErrForwardedStateUnreadable, context.DeadlineExceeded), "observation_failed"},
		"unclassified establishment": {errors.New("owner exited"), ""},
	} {
		if got := guiSessionHelperFailureReason(tc.err); got != tc.want {
			t.Errorf("%s: reason %q, want %q", name, got, tc.want)
		}
	}
}

// failingOwnerRouting fails every owner preparation with one cause.
type failingOwnerRouting struct{ err error }

func (r failingOwnerRouting) EnsurePrivate(context.Context, *taskdir.Store, infrastructure.LaunchContext) (infrastructure.Disposition, error) {
	return infrastructure.Disposition{}, r.err
}

func (r failingOwnerRouting) RecoverSaved(context.Context, *taskdir.Store, infrastructure.LaunchContext, infrastructure.SavedBindingSource) (infrastructure.Disposition, error) {
	return infrastructure.Disposition{}, r.err
}

func (r failingOwnerRouting) PrepareContinuation(context.Context, *taskdir.Store, infrastructure.LaunchContext, infrastructure.SavedBindingSource) (infrastructure.Disposition, error) {
	return infrastructure.Disposition{}, r.err
}

func (r failingOwnerRouting) MigrateOwn(context.Context, *taskdir.Store, infrastructure.LaunchContext) (infrastructure.Disposition, infrastructure.ManualMigrationReport, error) {
	return infrastructure.Disposition{}, infrastructure.ManualMigrationReport{}, r.err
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
	writeSupervisorProbeExecutables(t, rootID, client, daemon)
	cause := fmt.Errorf("%w: %w", guisession.ErrUnresolved, context.DeadlineExceeded)
	deps := Dependencies{ResourceChecker: fixtureResources, InitialSupervisorExecutable: client, ownerRouting: failingOwnerRouting{err: cause}, Environment: []string{}}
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
