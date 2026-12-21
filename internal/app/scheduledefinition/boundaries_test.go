package scheduledefinition_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulecli"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestScheduleCreateBusyInitializationHasNoInspectGuidance(t *testing.T) {
	a := schedulefixture.CreateArgs(t)
	state, err := taskdir.InitStore(a.Root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := state.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	owner, err := scheduler.AcquireOwnerLease(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := owner.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	response, code := schedulecli.Create(t, a)
	assertScheduleBusyCreateResponse(t, response, code)
	assertScheduleDatabaseAbsent(t, a.Root)
	list, listCode, _ := schedulefixture.Run(t, app.Run, a.Root, "list")
	if listCode != 0 || list.Schedules == nil || len(*list.Schedules) != 0 {
		t.Fatalf("list under owner lease code=%d response=%+v", listCode, list)
	}
	assertScheduleDatabaseAbsent(t, a.Root)
	if err = owner.Close(); err != nil {
		t.Fatal(err)
	}
	if response, code = schedulecli.Create(t, a); code != 3 || !response.Schedule.Saved {
		t.Fatalf("create after owner release code=%d response=%+v", code, response)
	}
	show, showCode, _ := schedulefixture.Run(t, app.Run, a.Root, "show", schedulefixture.ID)
	if showCode != 0 || show.Schedule == nil || show.Schedule.State != contract.StateEnabled {
		t.Fatalf("show after owner release code=%d response=%+v", showCode, show)
	}
}

func assertScheduleBusyCreateResponse(t *testing.T, response controlresponse.Envelope, code int) {
	t.Helper()
	if code != 1 || response.Schedule == nil || response.Schedule.ID != schedulefixture.ID || response.Error == "" {
		t.Fatalf("busy create code=%d response=%+v", code, response)
	}
	if response.Schedule.NextAction != "" {
		t.Fatalf("pre-write initialization failure requested inspection: %q", response.Schedule.NextAction)
	}
}

func assertScheduleDatabaseAbsent(t *testing.T, root string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(root, ".scheduler", "schedules.sqlite")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scheduler database exists or cannot be inspected: %v", err)
	}
}
