package app

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	admissionfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/guardian"
	"github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	testsupportcore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

var errUnboundWorkerObservation = errors.New("injected worker identity observation failure")

// A started worker whose process identity cannot be observed never receives
// its hello acknowledgement, so it can launch nothing. The live guardian must
// still persist the exact child Wait without a bound identity, prove the
// cooperative scope empty, and release its owner instead of retrying forever.
func TestLifetimeGuardianClosesCooperativeScopeWhenWorkerIdentityIsUnobservable(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(testsupportcore.CanonicalTempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, request := newAppTaskInStore(t, store, lifetimeGuardianTestTaskID, false, nil)
	t.Cleanup(func() { closeAppTestTask(t, store, td) })

	fixture := testsupport.NewRecordFixture(
		t,
		request.RootID,
		request.TaskID,
		task.LifetimeOwnerTask,
		time.Now().Add(time.Minute).UTC(),
		td,
		func(ctx context.Context) (guardian.Owner, error) {
			return td.AcquireLifetimeOwner(ctx)
		},
		func(options *guardian.Options) {
			options.ObserveWorker = func(*exec.Cmd) (lifetime.ProcessRef, error) {
				return lifetime.ProcessRef{}, errUnboundWorkerObservation
			}
		},
	)
	fixture.SetWorkerWaitError(errors.New("worker exited after its control connection closed"))
	fixture.ReleaseWorker()

	if runErr := fixture.WaitRun(t); !errors.Is(runErr, errUnboundWorkerObservation) {
		t.Fatalf("guardian result = %v, want the observation failure", runErr)
	}
	requireUnboundWorkerClosure(t, td)
}

// requireUnboundWorkerClosure checks the durable closure a live guardian leaves
// for a cooperative worker whose identity was never recorded, and that the
// guardian released its lifetime owner.
func requireUnboundWorkerClosure(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	registration, err := td.ReadLifetimeRegistration()
	if err != nil {
		t.Fatal(err)
	}
	if registration.Assurance != task.LifetimeAssuranceCooperative {
		t.Fatalf("registration assurance = %q, want cooperative", registration.Assurance)
	}
	if _, err = td.ReadLifetimeWorker(); !task.RecordAbsent(err) {
		t.Fatalf("worker identity record = %v, want absent", err)
	}
	wait, err := td.ReadLifetimeWorkerWait()
	if err != nil {
		t.Fatal(err)
	}
	if wait.WorkerSHA256 != "" || wait.ChildPID != 303 || wait.Result != task.LifetimeWorkerWaitError {
		t.Fatalf("worker Wait = %+v, want the unbound started child Wait", wait)
	}
	termination, err := td.ReadLifetimeTermination()
	if err != nil {
		t.Fatal(err)
	}
	if termination.Cause != task.LifetimeTerminationRecovery || !termination.ScopeEmpty || termination.LaunchCount != 0 {
		t.Fatalf("termination = %+v, want empty recovery termination without launches", termination)
	}
	requireUnboundWorkerOwnerReleased(t, td)
}

// requireUnboundWorkerOwnerReleased checks the closure proof and that the
// guardian released its lifetime owner.
func requireUnboundWorkerOwnerReleased(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	proof, err := guardian.ReadClosureProof(t.Context(), td)
	if err != nil {
		t.Fatalf("closure proof: %v", err)
	}
	if proof.Kind() != task.LifetimeClosureRegisteredNative {
		t.Fatalf("closure kind = %q, want registered native", proof.Kind())
	}
	owner, err := td.TryAcquireLifetimeOwner()
	if err != nil {
		t.Fatalf("lifetime owner was not released: %v", err)
	}
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
}

// recordUnboundWorkerWait leaves the durable state of a guardian that stopped
// after persisting the unbound child Wait and before recording termination.
func recordUnboundWorkerWait(t *testing.T, td *taskdir.TaskDir, scopeID, bootID string, deadline time.Time) {
	t.Helper()
	plan := "pg:" + strings.Repeat("0", 32)
	if _, err := td.RecordLifetimeIntent(taskdir.LifetimeIntentFacts{
		ScopeKind: task.LifetimeScopeProcessGroup,
		Assurance: task.LifetimeAssuranceCooperative,
		ScopePlan: plan,
		BootID:    bootID,
		Deadline:  deadline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := td.RecordLifetimeRegistration(taskdir.LifetimeRegistrationFacts{
		ScopeKind: task.LifetimeScopeProcessGroup,
		Assurance: task.LifetimeAssuranceCooperative,
		ScopeID:   scopeID,
		BootID:    bootID,
		Deadline:  deadline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := td.RecordLifetimeWorkerWait(taskdir.LifetimeWorkerWaitFacts{
		ChildPID: 303,
		Result:   task.LifetimeWorkerWaitError,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRecoverTaskLifetimeClosesUnboundWorkerWaitAfterReboot(t *testing.T) {
	store, td, _ := newAppTestTask(t, false)
	defer closeAppTestTask(t, store, td)
	recordUnboundWorkerWait(t, td, "pg:"+strings.Repeat("0", 32), admissionfixture.DifferentNativeBootID(t), time.Now().Add(time.Minute))

	if err := guardian.RecoverTaskLifetime(t.Context(), td); err != nil {
		t.Fatalf("previous-boot recovery: %v", err)
	}
	termination, err := td.ReadLifetimeTermination()
	if err != nil {
		t.Fatal(err)
	}
	if termination.Cause != task.LifetimeTerminationPreviousBoot {
		t.Fatalf("termination cause = %q, want previous boot", termination.Cause)
	}
	wait, err := td.ReadLifetimeWorkerWait()
	if err != nil {
		t.Fatal(err)
	}
	if wait.Result != task.LifetimeWorkerWaitError || wait.ChildPID != 303 {
		t.Fatalf("worker Wait = %+v, want the preserved native Wait", wait)
	}
	proof, err := guardian.ReadClosureProof(t.Context(), td)
	if err != nil {
		t.Fatalf("closure proof: %v", err)
	}
	if proof.Kind() != task.LifetimeClosureRegisteredNative {
		t.Fatalf("closure kind = %q, want registered native", proof.Kind())
	}
}

// A durable started-worker Wait means this lifetime already spent its single
// worker launch. A replayed guardian must not start a second worker.
func TestLifetimeGuardianReplayRefusesLaunchAfterUnboundWorkerWait(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(testsupportcore.CanonicalTempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, request := newAppTaskInStore(t, store, lifetimeGuardianTestTaskID, false, nil)
	t.Cleanup(func() { closeAppTestTask(t, store, td) })
	deadline := time.Now().Add(time.Minute).UTC()
	// The record fixture registers scope "test-scope" under boot "test-boot".
	recordUnboundWorkerWait(t, td, "test-scope", "test-boot", deadline)

	var starts atomic.Int32
	fixture := testsupport.NewRecordFixture(
		t,
		request.RootID,
		request.TaskID,
		task.LifetimeOwnerTask,
		deadline,
		td,
		func(ctx context.Context) (guardian.Owner, error) {
			return td.AcquireLifetimeOwner(ctx)
		},
		func(options *guardian.Options) {
			options.StartWorker = func(*exec.Cmd) error {
				starts.Add(1)
				return errors.New("replayed guardian started a second worker")
			}
		},
	)
	fixture.ReleaseWorker()

	if runErr := fixture.WaitRun(t); !errors.Is(runErr, task.ErrTerminalTask) {
		t.Fatalf("replayed guardian = %v, want terminal refusal", runErr)
	}
	if count := starts.Load(); count != 0 {
		t.Fatalf("replayed guardian started %d workers", count)
	}
}
