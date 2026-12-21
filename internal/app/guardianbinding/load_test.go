package guardianbinding

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	lifecyclefixturebudgetfixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestLifetimeGuardianRunStatePollsDurableUserStop(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, req := lifecyclefixture.NewAppTaskInStoreWithSupervisorConfig(t, store, strings.Repeat("c", 32), false, nil, filepath.Join(store.Root, "pueue.yml"))
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	lifecyclefixturebudgetfixture.PrepareAppBudgetRecords(t, td)

	state, err := Load(store, runnerargs.Values{TaskID: req.TaskID})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := state.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if state.Options().UserStop == nil {
		t.Fatal("production task guardian has no durable user-stop observer")
	}
	requested, err := state.Options().UserStop()
	if err != nil || requested {
		t.Fatalf("initial user stop = %t, error = %v", requested, err)
	}
	permit, err := td.PrepareStop(strings.Repeat("d", 32), "user", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	requested, err = state.Options().UserStop()
	if err != nil || !requested {
		t.Fatalf("durable user stop = %t, error = %v", requested, err)
	}
}

func TestInspectionLifetimeGuardianRunStateHasNoTaskUserStopObserver(t *testing.T) {
	store, operation, _ := cleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultUnavailable, false)
	state, err := Load(store, runnerargs.Values{
		TaskID:     operation.Request().TaskID,
		Inspection: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := state.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if state.Options().UserStop != nil {
		t.Fatal("inspection guardian inherited the task-only user-stop observer")
	}
}
