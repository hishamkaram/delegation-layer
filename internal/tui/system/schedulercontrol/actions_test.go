package schedulercontrol_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host"
	schedulestorage "github.com/hishamkaram/delegation-layer/internal/scheduler/storage"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/system"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/internal/actionfixture"
)

func TestSchedulerMigrationActionRespectsLiveHostLease(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	lease, err := host.AcquireHostLease(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	backend := app.NewWorkbench(app.Dependencies{Environment: []string{}})
	action := actionfixture.Find(t, system.NewSection(backend, app.Arguments{Values: commandinput.Values{Root: store.Root}}, t.TempDir()).Actions, "scheduler-migrate")
	if !action.Confirm || action.Kind != session.Effect {
		t.Fatal("migration bypasses confirmation")
	}
	feedback := action.Run(t.Context(), action.Arguments)
	if !errors.Is(feedback.Err, task.ErrLockBusy) {
		t.Fatalf("migration bypassed live host owner: %+v", feedback)
	}
	opened, openErr := schedulestorage.Open(t.Context(), store)
	if opened != nil {
		t.Cleanup(func() {
			if closeErr := opened.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	if !errors.Is(openErr, os.ErrNotExist) {
		t.Fatalf("refused migration initialized storage: %v", openErr)
	}
}
