package guardianrun_test

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	admissionlifetimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/lifetimefixture"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

var errUnboundWorkerObservation = errors.New("injected worker identity observation failure")

// A started worker whose process identity cannot be observed never receives
// its hello acknowledgement, so it can launch nothing. The live guardian must
// still persist the exact child Wait without a bound identity, prove the
// cooperative scope empty, and release its owner instead of retrying forever.
func TestLifetimeGuardianClosesCooperativeScopeWhenWorkerIdentityIsUnobservable(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, request := lifecyclefixture.NewAppTaskInStore(t, store, testsupport.TaskID, false, nil)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })

	// The worker exits on its own. The fixture's kill port only releases its
	// fake worker, so inject the diagnostic at the real child's sole Wait.
	worker := exec.Command("true")
	worker.Dir = t.TempDir()
	waitErr := errors.New("worker exited after its control connection closed")
	fixture := testsupport.NewRecordFixture(
		t,
		request.RootID,
		request.TaskID,
		lifetimerecord.LifetimeOwnerTask,
		time.Now().Add(time.Minute).UTC(),
		td,
		func(ctx context.Context) (guardiansetup.Owner, error) {
			return td.AcquireLifetimeOwner(ctx)
		},
		func(options *guardiansetup.Options) {
			options.Worker = worker
			options.StartWorker = nil
			options.AwaitWorkerPIDVacant = nil
			options.WaitWorker = func(cmd *exec.Cmd) error {
				return errors.Join(cmd.Wait(), waitErr)
			}
			options.ObserveWorker = func(*exec.Cmd) (processidentity.ProcessRef, error) {
				return processidentity.ProcessRef{}, errUnboundWorkerObservation
			}
		},
	)
	fixture.ReleaseWorker()

	if runErr := fixture.WaitRun(t); !errors.Is(runErr, errUnboundWorkerObservation) || !errors.Is(runErr, waitErr) {
		t.Fatalf("guardian result = %v, want observation and Wait failures", runErr)
	}
	if worker.ProcessState == nil || !worker.ProcessState.Success() {
		t.Fatalf("worker was not successfully reaped: %v", worker.ProcessState)
	}
	requireUnboundWorkerClosure(t, td, worker.ProcessState.Pid())
}

// requireUnboundWorkerClosure checks the durable closure a live guardian leaves
// for a cooperative worker whose identity was never recorded, and that the
// guardian released its lifetime owner.
func requireUnboundWorkerClosure(t *testing.T, td *taskdir.TaskDir, pid int) {
	t.Helper()
	registration, err := td.ReadLifetimeRegistration()
	if err != nil {
		t.Fatal(err)
	}
	if registration.Assurance != lifetimerecord.LifetimeAssuranceCooperative {
		t.Fatalf("registration assurance = %q, want cooperative", registration.Assurance)
	}
	if _, err = td.ReadLifetimeWorker(); !task.RecordAbsent(err) {
		t.Fatalf("worker identity record = %v, want absent", err)
	}
	wait, err := td.ReadLifetimeWorkerWait()
	if err != nil {
		t.Fatal(err)
	}
	if wait.WorkerSHA256 != "" || wait.ChildPID != pid || wait.Result != lifetimerecord.LifetimeWorkerWaitError ||
		wait.ExitCode == nil || *wait.ExitCode != 0 {
		t.Fatalf("worker Wait = %+v, want the unbound started child Wait", wait)
	}
	termination, err := td.ReadLifetimeTermination()
	if err != nil {
		t.Fatal(err)
	}
	if termination.Cause != lifetimerecord.LifetimeTerminationRecovery || !termination.ScopeEmpty || termination.LaunchCount != 0 {
		t.Fatalf("termination = %+v, want empty recovery termination without launches", termination)
	}
	requireUnboundWorkerOwnerReleased(t, td)
}

// requireUnboundWorkerOwnerReleased checks the closure proof and that the
// guardian released its lifetime owner.
func requireUnboundWorkerOwnerReleased(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	proof, err := guardianclosure.ReadClosureProof(t.Context(), td)
	if err != nil {
		t.Fatalf("closure proof: %v", err)
	}
	if proof.Kind() != lifetimeclosure.LifetimeClosureRegisteredNative {
		t.Fatalf("closure kind = %q, want registered native", proof.Kind())
	}
	owner, err := ownerlease.Acquire(t.Context(), t, td.TryAcquireLifetimeOwnerContext)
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
	if _, err := td.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: plan,
		BootID:    bootID,
		Deadline:  deadline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := td.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   scopeID,
		BootID:    bootID,
		Deadline:  deadline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := td.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		ChildPID: 303,
		Result:   lifetimerecord.LifetimeWorkerWaitError,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRecoverTaskLifetimeClosesUnboundWorkerWaitAfterReboot(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	recordUnboundWorkerWait(t, td, "pg:"+strings.Repeat("0", 32), admissionlifetimefixture.DifferentNativeBootID(t), time.Now().Add(time.Minute))

	if err := guardianrecovery.RecoverTaskLifetime(t.Context(), td); err != nil {
		t.Fatalf("previous-boot recovery: %v", err)
	}
	termination, err := td.ReadLifetimeTermination()
	if err != nil {
		t.Fatal(err)
	}
	if termination.Cause != lifetimerecord.LifetimeTerminationPreviousBoot {
		t.Fatalf("termination cause = %q, want previous boot", termination.Cause)
	}
	wait, err := td.ReadLifetimeWorkerWait()
	if err != nil {
		t.Fatal(err)
	}
	if wait.Result != lifetimerecord.LifetimeWorkerWaitError || wait.ChildPID != 303 {
		t.Fatalf("worker Wait = %+v, want the preserved native Wait", wait)
	}
	proof, err := guardianclosure.ReadClosureProof(t.Context(), td)
	if err != nil {
		t.Fatalf("closure proof: %v", err)
	}
	if proof.Kind() != lifetimeclosure.LifetimeClosureRegisteredNative {
		t.Fatalf("closure kind = %q, want registered native", proof.Kind())
	}
}

// A durable started-worker Wait means this lifetime already spent its single
// worker launch. A replayed guardian must not start a second worker.
func TestLifetimeGuardianReplayRefusesLaunchAfterUnboundWorkerWait(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, request := lifecyclefixture.NewAppTaskInStore(t, store, testsupport.TaskID, false, nil)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	deadline := time.Now().Add(time.Minute).UTC()
	// The record fixture registers scope "test-scope" under boot "test-boot".
	recordUnboundWorkerWait(t, td, "test-scope", "test-boot", deadline)

	var starts atomic.Int32
	fixture := testsupport.NewRecordFixture(
		t,
		request.RootID,
		request.TaskID,
		lifetimerecord.LifetimeOwnerTask,
		deadline,
		td,
		func(ctx context.Context) (guardiansetup.Owner, error) {
			return td.AcquireLifetimeOwner(ctx)
		},
		func(options *guardiansetup.Options) {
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
