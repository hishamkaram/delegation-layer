package staged_test

import (
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/staged"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submitcommit"
)

func TestOrdinaryRecoveryReadsCurrentLaunchRefusal(t *testing.T) {
	fixture := teamfixture.New(t)
	if err := fixture.TaskDir.RequireTaskLaunchPermissionContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	permit, err := fixture.TaskDir.PrepareStop("fedcba9876543210fedcba9876543210", "user", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	if err = fixture.TaskDir.RequireTaskLaunchPermissionContext(t.Context()); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("current stop did not refuse launch: %v", err)
	}
	// Nil command resources are deliberately unreachable after the canonical
	// stop check. Neither path may prepare an actuator or invent a new receipt.
	submitted := submitcommit.SubmitWithClientContext(t.Context(), fixture.TaskDir, fixture.Request, fixture.Meta, nil, "", nil)
	if !errors.Is(submitted.Err(), task.ErrTerminalTask) {
		t.Fatalf("submission passed current refusal: %v", submitted.Err())
	}
	_, err = staged.RecoverStagedSubmission(t.Context(), fixture.Store.Root, fixture.TaskDir, nil, queueobservation.Observation{})
	if !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("recovery passed current refusal: %v", err)
	}
}
