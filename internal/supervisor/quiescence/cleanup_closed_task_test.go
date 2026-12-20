package quiescence_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/cleanup"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	lifecyclefixturebudgetfixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"
	lifecyclefixturelifetimefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/lifetimefixture"
)

func recordMigrationClosure(t *testing.T, td *taskdir.TaskDir, cause string, wait bool) {
	t.Helper()
	lifecyclefixturelifetimefixture.RecordRecoverableLifetime(t, td, "migration-test-boot")
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := owner.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if wait {
		worker, readErr := td.ReadLifetimeWorkerContext(t.Context())
		if readErr != nil {
			t.Fatal(readErr)
		}
		data, marshalErr := controlrecord.MarshalCanonical(worker)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		code := 1
		if _, err = td.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{
			WorkerSHA256: taskdigest.ComputeSHA256(data), ChildPID: worker.PID,
			Result: lifetimerecord.LifetimeWorkerWaitExitError, ExitCode: &code,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = td.RecordLifetimeTerminationContext(t.Context(), cause); err != nil {
		t.Fatal(err)
	}
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationAcceptsClosedUnpublishedTaskButCleanupRetainsRow(t *testing.T) {
	for _, cause := range []string{lifetimerecord.LifetimeTerminationBudget, lifetimerecord.LifetimeTerminationRequested} {
		t.Run(cause, func(t *testing.T) {
			store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
			t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
			meta := lifecyclefixturebudgetfixture.PrepareAppBudgetRecords(t, td)
			recordMigrationClosure(t, td, cause, true)
			label := "delegate:" + store.RootID + ":" + td.TaskID
			job := queuestatus.Job{ID: 7, Label: &label, State: queueprotocol.StateEnded, Group: "default"}
			group := supervisorgeneration.InspectionGroup(store.RootID, meta.SupervisorConfig)
			cleanup := supervisorcleanup.NewCleanup(nil, nil)
			if err := cleanup.InspectEndedJob(t.Context(), store, group, job); err != nil {
				t.Fatalf("closed unpublished task blocks migration: %v", err)
			}
			plan, err := cleanup.AuthorizeSuccessfulCleanup(t.Context(), store.Root, meta.SupervisorConfig, []queuestatus.Job{job})
			if err != nil || len(plan.RemoveIDs) != 0 {
				t.Fatalf("unpublished task row removed: %+v %v", plan, err)
			}
			result, err := td.Inspect()
			if err != nil || result.Publication != task.PublicationUnknown || result.SealExists || result.OutcomeExists {
				t.Fatalf("migration fabricated publication: %+v %v", result, err)
			}
		})
	}
}

func TestMigrationRefusesIncompleteUnpublishedTaskEvidence(t *testing.T) {
	for _, mode := range []string{"no-closure", "no-worker-wait", "runner-held", "pending-payload", "bad-receipt", "corrupt-closure"} {
		t.Run(mode, func(t *testing.T) {
			store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
			t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
			meta := lifecyclefixturebudgetfixture.PrepareAppBudgetRecords(t, td)
			prepareIncompleteMigrationEvidence(t, td, mode)
			label := "delegate:" + store.RootID + ":" + td.TaskID
			job := queuestatus.Job{ID: 7, Label: &label, State: queueprotocol.StateEnded, Group: "default"}
			if mode == "bad-receipt" {
				job.ID = 8
			}
			group := supervisorgeneration.InspectionGroup(store.RootID, meta.SupervisorConfig)
			err := supervisorcleanup.NewCleanup(nil, nil).InspectEndedJob(t.Context(), store, group, job)
			if err == nil {
				t.Fatal("incomplete or conflicting task evidence authorized migration")
			}
			if mode == "bad-receipt" && !errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
				t.Fatalf("receipt mismatch lost error: %v", err)
			}
		})
	}
}

func prepareIncompleteMigrationEvidence(t *testing.T, td *taskdir.TaskDir, mode string) {
	t.Helper()
	if mode != "no-closure" {
		recordMigrationClosure(t, td, lifetimerecord.LifetimeTerminationBudget, mode != "no-worker-wait")
	}
	switch mode {
	case "runner-held":
		holdMigrationRunner(t, td)
	case "pending-payload":
		if err := os.WriteFile(filepath.Join(td.Dir, "result.txt"), []byte("not selected"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "corrupt-closure":
		if err := os.WriteFile(filepath.Join(td.Dir, "lifetime", "terminated.json"), []byte("not JSON"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func holdMigrationRunner(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	lease, err := filelease.OpenLockFile(filepath.Join(td.Dir, ".run.lock"), filelease.LockLevelRun)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = lease.LockEX(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if unlockErr := lease.Unlock(); unlockErr != nil {
			t.Error(unlockErr)
		}
	})
}

// migrationLifetimeBarrierFault fails the barrier of one lifetime record
// directory.
type migrationLifetimeBarrierFault struct {
	faultfixture.BaseFaultInjector

	target string
}

func (f *migrationLifetimeBarrierFault) OnDirBarrier(path string) error {
	if path == f.target {
		return errors.New("injected lifetime directory barrier failure")
	}
	return nil
}

// Migration proceeds on a closed unpublished task only once its closure is
// durable: a closure whose records a crash could still remove blocks it.
func TestMigrationRequiresDurableClosure(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	meta := lifecyclefixturebudgetfixture.PrepareAppBudgetRecords(t, td)
	recordMigrationClosure(t, td, lifetimerecord.LifetimeTerminationBudget, true)
	label := "delegate:" + store.RootID + ":" + td.TaskID
	job := queuestatus.Job{ID: 7, Label: &label, State: queueprotocol.StateEnded, Group: "default"}
	group := supervisorgeneration.InspectionGroup(store.RootID, meta.SupervisorConfig)

	store.SetFaultInjector(&migrationLifetimeBarrierFault{target: filepath.Join(td.Dir, "lifetime")})
	err := supervisorcleanup.NewCleanup(nil, nil).InspectEndedJob(t.Context(), store, group, job)
	store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("migration over an unacknowledged closure = %v, want uncertain durability", err)
	}
	if err = supervisorcleanup.NewCleanup(nil, nil).InspectEndedJob(t.Context(), store, group, job); err != nil {
		t.Fatalf("migration over a durable closure: %v", err)
	}
}
