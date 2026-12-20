package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// These are policy records, not native Start/Wait proof. Native acceptance
// produces the actual future task through its installed provider/guardian.
func recordClosedFixtureTask(t *testing.T, td *taskdir.TaskDir) *lifetimerecord.LifetimeWorkerWaitRecord {
	t.Helper()
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	deadline := time.Now().Add(time.Minute)
	_, err = td.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "fixture-scope", BootID: "fixture-boot", Deadline: deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = td.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID: "fixture-scope", BootID: "fixture-boot", Deadline: deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := td.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 4242, ProcessStart: "fixture-worker", BootID: "fixture-boot"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(worker)
	if err != nil {
		t.Fatal(err)
	}
	exitCode := 0
	waited, err := td.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: taskdigest.ComputeSHA256(data), ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: &exitCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationCompleted); err != nil {
		t.Fatal(err)
	}
	return waited
}

func TestTaskClosureObserverExcludesUnrelatedInspectionAndRespectsOwner(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, false)
	waited := recordClosedFixtureTask(t, td)
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	binding := meta.SupervisorConfig
	binding.ConfigPath = supervisorroot.ConfigPath(store.Root)
	op, err := openFixtureInspection(t.Context(), store, request.CanonicalCwd, strings.Repeat("d", 32), "/fixture/helper", "/fixture/sleep", binding)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := op.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	observed, err := observeTaskClosure(t.Context(), store.Root, td.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(waited)
	if err != nil {
		t.Fatal(err)
	}
	if !observed.Closed || observed.Kind != executionclosure.ConnectorClosureRegisteredNative || observed.ReferenceSHA256 != taskdigest.ComputeSHA256(data) {
		t.Fatalf("exact task canonical closure missing: %+v", observed)
	}
	if _, err = os.Stat(filepath.Join(store.Root, "inspections", op.Request().IdentityID(), "request.json")); err != nil {
		t.Fatal(err)
	}
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	observed, observeErr := observeTaskClosure(t.Context(), store.Root, td.TaskID)
	releaseErr := owner.Release()
	if err = errors.Join(observeErr, releaseErr); err != nil {
		t.Fatal(err)
	}
	if observed.Closed || observed.PendingReason != executionclosure.ConnectorClosureOwnerBusy {
		t.Fatalf("observer bypassed exact task owner: %+v", observed)
	}
}

func TestTaskClosureObserverNeverInitializesMissingRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	if _, err := observeTaskClosure(t.Context(), root, strings.Repeat("a", 32)); err == nil {
		t.Fatal("missing root accepted")
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("observation created root: %v", err)
	}
}
