package guardian

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/ownerfixture"
	guardianrecordfixture "github.com/hishamkaram/delegation-layer/internal/guardian/internal/recordfixture"
	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/scopefixture"
	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/launchset"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestLifetimeGuardianRefusesFreshExpiredWorkBeforeCreatingScope(t *testing.T) {
	for _, ownerKind := range []string{lifetimerecord.LifetimeOwnerTask, lifetimerecord.LifetimeOwnerInspection} {
		t.Run(ownerKind, func(t *testing.T) {
			assertLifetimeGuardianRefusesFreshExpiredWork(t, ownerKind)
		})
	}
}

func assertLifetimeGuardianRefusesFreshExpiredWork(t *testing.T, ownerKind string) {
	t.Helper()
	serverConn, clientConn := net.Pipe()
	t.Cleanup(func() {
		if closeErr := serverConn.Close(); closeErr != nil {
			t.Errorf("close server connection: %v", closeErr)
		}
	})
	t.Cleanup(func() {
		if closeErr := clientConn.Close(); closeErr != nil {
			t.Errorf("close client connection: %v", closeErr)
		}
	})
	timeline := &guardiantimeline.Timeline{}
	owner := ownerfixture.New(timeline)
	records := guardianrecordfixture.New(guardianrecordfixture.Script{Timeline: timeline, OwnerKind: ownerKind})
	scopeCalls := 0
	startCalls := 0
	deadline := time.Now().Add(-time.Second)
	guardian, err := New(guardiansetup.Options{
		RootID: guardianrecordfixture.RootID, TaskID: guardianrecordfixture.TaskID,
		OwnerKind: ownerKind, Deadline: deadline, Records: records,
		AcquireOwner:   func(context.Context) (guardiansetup.Owner, error) { return owner, nil },
		ReconcileOwned: func(context.Context) error { return nil },
		Worker:         exec.Command("unused-lifetime-worker"), Connection: serverConn,
		ScopeFactory: func(lifetimeplan.Plan) (guardiansetup.Scope, error) {
			scopeCalls++
			return nil, errors.New("scope must not be created")
		},
		StartWorker: func(*exec.Cmd) error {
			startCalls++
			return errors.New("worker must not start")
		},
		Now: func() time.Time { return deadline },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = guardian.Run(t.Context()); !errors.Is(err, errLifetimeGuardianDeadline) {
		t.Fatalf("Run error = %v, want deadline", err)
	}
	if scopeCalls != 0 || startCalls != 0 || records.IntentCount() != 0 || len(records.RegistrationFactsSnapshot()) != 0 {
		t.Fatalf("expired work created state: scope=%d start=%d intents=%d registrations=%d",
			scopeCalls, startCalls, records.IntentCount(), len(records.RegistrationFactsSnapshot()))
	}
	if owner.Releases() != 1 {
		t.Fatalf("owner releases = %d, want 1", owner.Releases())
	}
}

func TestLifetimeGuardianRejectsLaunchBeyondSharedLimitBeforeAck(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	for sequence := uint64(1); sequence <= launchset.MaxLifetimeLaunches; sequence++ {
		f.callMust(t, "begin", f.message(guardianwire.Begin, sequence, 0))
		f.callMust(t, "failed", f.message(guardianwire.Failed, sequence, 0))
	}
	f.callRefused(t, "launch beyond shared limit", f.message(guardianwire.Begin, launchset.MaxLifetimeLaunches+1, 0), guardianwire.CodeInvalidOrder)
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func TestLifetimeGuardianDoesNotDestroyBeforeTerminationIsDurable(t *testing.T) {
	wantErr := errors.New("termination write failed")
	retryEntered := make(chan struct{})
	retryRelease := make(chan struct{})
	var retryOnce sync.Once
	f := newLifetimeGuardianTestFixtureWithOptions(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		nil,
		func(options *guardiansetup.Options) {
			records := lifetimeGuardianTestRecordsFromOptions(t, options)
			records.Configure(func(script *guardianrecordfixture.Script) {
				script.TerminationErr = wantErr
			})
			options.FinalizationBackoff = func(ctx context.Context, _ time.Duration) error {
				retryOnce.Do(func() { close(retryEntered) })
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-retryRelease:
					records.Configure(func(script *guardianrecordfixture.Script) {
						script.TerminationErr = nil
					})
					return nil
				}
			}
		},
	)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callRefused(t, "close despite termination write failure", f.message(guardianwire.Close, 0, 0), guardianwire.CodeTermination)
	f.worker.Release()
	waitForLifetimeGuardianTerminationRetry(t, retryEntered)
	destroy, release := f.scope.DisposalCounts()
	if destroy != 0 || release != 0 {
		t.Fatalf("scope disposal before durable termination = destroy %d release %d, want 0/0", destroy, release)
	}
	events := f.timeline.Snapshot()
	if guardiantimeline.Index(events, "scope-destroy") >= 0 || guardiantimeline.Index(events, "release") >= 0 {
		t.Fatalf("scope or owner was released before durable termination: %v", events)
	}
	close(retryRelease)
	if err := f.waitRun(t); !errors.Is(err, wantErr) {
		t.Fatalf("Run error = %v, want original termination failure", err)
	}
	if destroy, release = f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("scope disposal after durable termination = destroy %d release %d, want 1/1", destroy, release)
	}
	assertFrozenLifetimeGuardianTerminationCause(t, f.records.TerminationCauses())
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "termination-record", "scope-destroy", "scope-release", "release")
}

func waitForLifetimeGuardianTerminationRetry(t *testing.T, retryEntered <-chan struct{}) {
	t.Helper()
	select {
	case <-retryEntered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("guardian did not retain authority for termination retry")
	}
}

func assertFrozenLifetimeGuardianTerminationCause(t *testing.T, causes []string) {
	t.Helper()
	if len(causes) < 2 {
		t.Fatalf("termination retry attempts = %v, want at least two", causes)
	}
	for _, cause := range causes[1:] {
		if cause != causes[0] {
			t.Fatalf("termination retry changed its frozen cause: %v", causes)
		}
	}
}

func TestLifetimeGuardianAcknowledgesAmbiguousTerminationWrite(t *testing.T) {
	wantErr := errors.New("termination acknowledgement lost")
	f := newLifetimeGuardianTestFixtureWithOptions(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		nil,
		func(options *guardiansetup.Options) {
			records := lifetimeGuardianTestRecordsFromOptions(t, options)
			records.Configure(func(script *guardianrecordfixture.Script) {
				script.TerminationErrors = []error{wantErr}
				script.TerminationCommitOnError = true
			})
		},
	)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("Run after ambiguous committed termination: %v", err)
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("ambiguous committed termination disposal = destroy %d release %d, want 1/1", destroy, release)
	}
}

func TestLifetimeGuardianDeadlineFencesBegin(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	if err := f.call(t, f.message(guardianwire.Hello, 0, 0)); err != nil {
		t.Fatalf("hello: %v", err)
	}
	f.setNow(time.Now().Add(2 * time.Hour))
	f.callRefusedOrClosed(t, "begin after deadline", f.message(guardianwire.Begin, 1, 0), guardianwire.CodeDeadline)
	f.worker.Release()
	if err := f.waitRun(t); err != nil && !errors.Is(err, errLifetimeGuardianDeadline) {
		t.Fatalf("run: %v", err)
	}
	causes := f.records.TerminationCauses()
	if len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationBudget {
		t.Fatalf("termination causes = %v, want [%s]", causes, lifetimerecord.LifetimeTerminationBudget)
	}
	start, wait := f.worker.Counts()
	if start != 1 || wait != 1 {
		t.Fatalf("worker calls = start %d wait %d, want 1/1", start, wait)
	}
}

func TestLifetimeGuardianFailedStartClearsAuthorization(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	if err := f.call(t, f.message(guardianwire.Hello, 0, 0)); err != nil {
		t.Fatalf("hello: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Begin, 1, 0)); err != nil {
		t.Fatalf("begin 1: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Failed, 1, 0)); err != nil {
		t.Fatalf("failed 1: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Begin, 2, 0)); err != nil {
		t.Fatalf("begin 2: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Failed, 2, 0)); err != nil {
		t.Fatalf("failed 2: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Close, 0, 0)); err != nil {
		t.Fatalf("close: %v", err)
	}
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := len(f.records.Launches()); got != 0 {
		t.Fatalf("launch records = %d, want 0", got)
	}
}

func TestLifetimeGuardianLaunchRecordUsesWorkContext(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "begin", f.message(guardianwire.Begin, 1, 0))
	f.callMust(t, "started", f.message(guardianwire.Started, 1, 404))

	launchDeadline := f.records.LaunchDeadline()
	if launchDeadline.IsZero() || !launchDeadline.Equal(f.guardian.options.Deadline) {
		t.Fatalf("launch record deadline = %v, want guardian deadline %v", launchDeadline, f.guardian.options.Deadline)
	}

	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func TestLifetimeGuardianLaunchRecordFailureCleansBeforeRefusal(t *testing.T) {
	wantErr := errors.New("launch record write failed")
	assertLifetimeGuardianLaunchRecordFailure(t, wantErr, func(records *guardianrecordfixture.Journal) {
		records.Configure(func(script *guardianrecordfixture.Script) {
			script.LaunchErr = wantErr
		})
	})
}

// A launch write that fails after its link may already be durable. The
// guardian replays the exact candidate before refusing, so a transient
// publication fault does not terminate a valid launch (#251 family).
func TestLifetimeGuardianAmbiguousLaunchRecordReplaysBeforeRefusal(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	f.records.Configure(func(script *guardianrecordfixture.Script) {
		script.LaunchErrors = []error{fmt.Errorf("%w: injected launch barrier failure", prooferr.ErrUncertainDurability)}
	})
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "begin", f.message(guardianwire.Begin, 1, 0))
	f.callMust(t, "started", f.message(guardianwire.Started, 1, 404))

	writes := f.records.Launches()
	if len(writes) != 2 || writes[0] != writes[1] {
		t.Fatalf("launch writes = %+v, want the original write and one exact replay", writes)
	}
	_, terminateCalls := f.scope.PendingCalls()
	if terminateCalls != 0 {
		t.Fatalf("guardian terminate calls = %d, want the replayed launch left running", terminateCalls)
	}

	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func TestLifetimeGuardianInvalidLaunchRecordCleansBeforeRefusal(t *testing.T) {
	assertLifetimeGuardianLaunchRecordFailure(t, errLifetimeGuardianLaunchRecord, func(records *guardianrecordfixture.Journal) {
		records.Configure(func(script *guardianrecordfixture.Script) {
			script.InvalidLaunchRecord = true
		})
	})
}

func assertLifetimeGuardianLaunchRecordFailure(t *testing.T, wantErr error, configure func(*guardianrecordfixture.Journal)) {
	t.Helper()
	f := newLifetimeGuardianTestFixture(t)
	f.scope.SetEmptyResults([]bool{false, true})
	configure(f.records)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "begin", f.message(guardianwire.Begin, 1, 0))
	f.callRefused(t, "started despite an invalid launch record", f.message(guardianwire.Started, 1, 404), guardianwire.CodeStarted)
	f.worker.Release()
	if err := f.waitRun(t); !errors.Is(err, wantErr) {
		t.Fatalf("run error = %v, want %v", err, wantErr)
	}
	if causes := f.records.TerminationCauses(); len(causes) != 1 {
		t.Fatalf("termination causes = %v, want one recovery record", causes)
	}
	events := f.timeline.Snapshot()
	guardiantimeline.AssertOrder(t, events, "launch-record", "scope-terminate", "termination-record")
	if f.guardian.authorizedSequence != 0 {
		t.Fatalf("authorized sequence = %d, want cleared after guardian cleanup", f.guardian.authorizedSequence)
	}
	pendingProofCalls, terminateCalls := f.scope.PendingCalls()
	if pendingProofCalls != 0 {
		t.Fatalf("pending-start proof calls = %d, want 0 after guardian cleanup", pendingProofCalls)
	}
	if terminateCalls != 1 {
		t.Fatalf("guardian terminate calls = %d, want 1", terminateCalls)
	}
}

func TestLifetimeGuardianWorkerStartFailureRecovers(t *testing.T) {
	startErr := errors.New("worker start failed")
	f := newLifetimeGuardianTestFixtureWithStartError(t, startErr)
	if err := f.waitRun(t); !errors.Is(err, startErr) {
		t.Fatalf("run error = %v, want worker start failure", err)
	}
	causes := f.records.TerminationCauses()
	if len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationRecovery {
		t.Fatalf("termination causes = %v, want [%s]", causes, lifetimerecord.LifetimeTerminationRecovery)
	}
	start, wait := f.worker.Counts()
	if start != 1 || wait != 0 {
		t.Fatalf("worker calls = start %d wait %d, want 1/0", start, wait)
	}
	waits := f.records.RecordedWorkerWaits()
	if len(waits) != 1 || waits[0].Result != lifetimerecord.LifetimeWorkerWaitNotStarted || waits[0].WorkerSHA256 != "" || waits[0].ChildPID != 0 || waits[0].ExitCode != nil {
		t.Fatalf("worker completion dispositions = %+v, want one not-started record", waits)
	}
}

func TestLifetimeGuardianStopTerminatesBeforeAck(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	f.scope.SetEmptyResults([]bool{false, true})
	if err := f.call(t, f.message(guardianwire.Hello, 0, 0)); err != nil {
		t.Fatalf("hello: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Begin, 1, 0)); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Started, 1, 202)); err != nil {
		t.Fatalf("started: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Stop, 0, 0)); err != nil {
		t.Fatalf("stop: %v", err)
	}
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}
	_, terminate, _ := f.scope.Counts()
	if terminate != 1 {
		t.Fatalf("terminate calls = %d, want 1", terminate)
	}
	causes := f.records.TerminationCauses()
	if len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationBudget {
		t.Fatalf("termination causes = %v, want [%s]", causes, lifetimerecord.LifetimeTerminationBudget)
	}
}

// The reason that a worker names is the one that the task records.
func TestLifetimeGuardianRecordsTheCauseOfAStop(t *testing.T) {
	for _, cause := range []string{lifetimerecord.LifetimeTerminationRecovery, silencepolicy.StopCauseOutputSilence} {
		t.Run(cause, func(t *testing.T) {
			f := newLifetimeGuardianTestFixture(t)
			f.scope.SetEmptyResults([]bool{false, true})
			if err := f.call(t, f.message(guardianwire.Hello, 0, 0)); err != nil {
				t.Fatal(err)
			}
			stop := f.message(guardianwire.Stop, 0, 0)
			stop.Cause = cause
			if err := f.call(t, stop); err != nil {
				t.Fatal(err)
			}
			f.worker.Release()
			if err := f.waitRun(t); err != nil {
				t.Fatal(err)
			}
			if causes := f.records.TerminationCauses(); len(causes) != 1 || causes[0] != cause {
				t.Fatalf("termination causes=%v, want [%s]", causes, cause)
			}
		})
	}
}

func TestLifetimeGuardianAcceptsConcurrentCleanupOnlyAfterEmptyRecheck(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	f.scope.SetEmptyResults([]bool{false, true})
	f.scope.SetTerminateErr(scopeerr.ErrUnverifiableLaunch)
	if err := f.call(t, f.message(guardianwire.Hello, 0, 0)); err != nil {
		t.Fatalf("hello: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Begin, 1, 0)); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Started, 1, 212)); err != nil {
		t.Fatalf("started: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Stop, 0, 0)); err != nil {
		t.Fatalf("stop after concurrent cleanup: %v", err)
	}
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}
	empty, terminate, _ := f.scope.Counts()
	if empty != 2 || terminate != 1 {
		t.Fatalf("scope calls empty=%d terminate=%d, want 2/1", empty, terminate)
	}
	causes := f.records.TerminationCauses()
	if len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationBudget {
		t.Fatalf("termination causes = %v", causes)
	}
}

func TestLifetimeGuardianPendingCooperativeStartUsesBoundOwnerProof(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	f.scope.SetEmptyResults([]bool{false, true})
	if err := f.call(t, f.message(guardianwire.Hello, 0, 0)); err != nil {
		t.Fatalf("hello: %v", err)
	}
	if err := f.waitForWorker(t); err != nil {
		t.Fatal(err)
	}
	if err := f.call(t, f.message(guardianwire.Begin, 1, 0)); err != nil {
		t.Fatalf("begin: %v", err)
	}
	closeDone := make(chan error, 1)
	go func() { closeDone <- f.call(t, f.message(guardianwire.Close, 0, 0)) }()
	select {
	case err := <-closeDone:
		if err == nil {
			t.Fatal("pending cooperative start was acknowledged")
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("pending start did not close the worker control channel")
	}
	f.worker.Release()
	if err := f.waitRun(t); errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("bound owner was rejected as unverifiable: %v", err)
	}
	if causes := f.records.TerminationCauses(); len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationCompleted {
		t.Fatalf("termination causes = %v, want [%s]", causes, lifetimerecord.LifetimeTerminationCompleted)
	}
	_, terminate, _ := f.scope.Counts()
	if terminate != 1 {
		t.Fatalf("cooperative scope terminate calls = %d, want 1 through bound owner proof", terminate)
	}
}

func TestLifetimeGuardianPendingStartFailsClosedWithoutProof(t *testing.T) {
	wantErr := scopeerr.ErrUnverifiableLaunch
	retryEntered := make(chan struct{})
	retryRelease := make(chan struct{})
	var retryOnce sync.Once
	f := newLifetimeGuardianTestFixtureWithOptions(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		nil,
		func(options *guardiansetup.Options) {
			options.FinalizationBackoff = func(ctx context.Context, _ time.Duration) error {
				retryOnce.Do(func() { close(retryEntered) })
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-retryRelease:
					return nil
				}
			}
		},
	)
	f.scope.SetPendingStartEmptyErr(wantErr)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	if err := f.waitForWorker(t); err != nil {
		t.Fatal(err)
	}
	f.callMust(t, "begin", f.message(guardianwire.Begin, 1, 0))
	closeDone := make(chan error, 1)
	go func() { closeDone <- f.call(t, f.message(guardianwire.Close, 0, 0)) }()
	select {
	case err := <-closeDone:
		if err == nil {
			t.Fatal("pending start was acknowledged without an emptiness proof")
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("pending start did not close the worker control channel")
	}
	f.worker.Release()
	select {
	case err := <-f.runDone:
		t.Fatalf("guardian escaped before pending-start proof became available: %v", err)
	case <-retryEntered:
	}
	if causes := f.records.TerminationCauses(); len(causes) != 0 {
		t.Fatalf("termination recorded without pending-start proof: %v", causes)
	}
	pendingCalls, _ := f.scope.PendingCalls()
	if pendingCalls == 0 {
		t.Fatal("pending-start proof was not attempted")
	}
	f.scope.SetPendingStartEmptyErr(nil)
	close(retryRelease)
	if err := f.waitRun(t); !errors.Is(err, wantErr) {
		t.Fatalf("run error = %v, want ErrUnverifiableLaunch", err)
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("finalized pending start disposal = destroy %d release %d, want 1/1", destroy, release)
	}
}

func TestLifetimeGuardianPendingStartTerminatesDiscoveredScopeBeforeRecord(t *testing.T) {
	pendingEmpty := false
	f := newLifetimeGuardianTestFixtureWithAssurance(t, nil, lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative)
	f.scope.SetPendingStartEmptyResult(pendingEmpty)
	f.scope.SetEmptyResults([]bool{false, true})
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	if err := f.waitForWorker(t); err != nil {
		t.Fatal(err)
	}
	f.callMust(t, "begin", f.message(guardianwire.Begin, 1, 0))
	closeDone := make(chan error, 1)
	go func() { closeDone <- f.call(t, f.message(guardianwire.Close, 0, 0)) }()
	select {
	case err := <-closeDone:
		if err == nil {
			t.Fatal("pending start was acknowledged before scope termination")
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("pending start did not close the worker control channel")
	}
	f.worker.Release()
	if err := f.waitRun(t); err == nil {
		t.Fatal("closed control channel must remain visible to the caller")
	}
	causes := f.records.TerminationCauses()
	if len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationCompleted {
		t.Fatalf("termination causes = %v, want [%s]", causes, lifetimerecord.LifetimeTerminationCompleted)
	}
	_, terminate, _ := f.scope.Counts()
	if terminate != 1 {
		t.Fatalf("pending-start scope terminate calls = %d, want 1", terminate)
	}
}

func TestLifetimeGuardianPendingExactStartRecordsOnlyAfterWorkerExitAndEmptyProof(t *testing.T) {
	f := newLifetimeGuardianTestFixtureWithAssurance(t, nil, lifetimebackend.KindCgroupV2, lifetimebackend.AssuranceExact)
	if err := f.call(t, f.message(guardianwire.Hello, 0, 0)); err != nil {
		t.Fatalf("hello: %v", err)
	}
	if err := f.waitForWorker(t); err != nil {
		t.Fatal(err)
	}
	if err := f.call(t, f.message(guardianwire.Begin, 1, 0)); err != nil {
		t.Fatalf("begin: %v", err)
	}
	closeDone := make(chan error, 1)
	go func() { closeDone <- f.call(t, f.message(guardianwire.Close, 0, 0)) }()
	select {
	case err := <-closeDone:
		if err == nil {
			t.Fatal("pending exact start was acknowledged before proof")
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("pending start did not close the worker control channel")
	}
	if causes := f.records.TerminationCauses(); len(causes) != 0 {
		t.Fatalf("termination recorded before worker exit: %v", causes)
	}
	f.worker.Release()
	if err := f.waitRun(t); err == nil {
		t.Fatal("closed control channel must remain visible to the caller")
	}
	causes := f.records.TerminationCauses()
	if len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationCompleted {
		t.Fatalf("termination causes = %v, want [%s]", causes, lifetimerecord.LifetimeTerminationCompleted)
	}
	events := f.timeline.Snapshot()
	guardiantimeline.AssertOrder(t, events, "worker-exited", "termination-record")
}

func TestLifetimeGuardianPendingStartFinalizesAfterNonzeroWorkerExit(t *testing.T) {
	waitErr := errors.New("worker exited after pending start was fenced")
	f := newLifetimeGuardianTestFixtureWithAssurance(t, nil, lifetimebackend.KindCgroupV2, lifetimebackend.AssuranceExact)
	f.worker.SetWaitError(waitErr)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	if err := f.waitForWorker(t); err != nil {
		t.Fatal(err)
	}
	f.callMust(t, "begin", f.message(guardianwire.Begin, 1, 0))
	closeDone := make(chan error, 1)
	go func() { closeDone <- f.call(t, f.message(guardianwire.Close, 0, 0)) }()
	select {
	case err := <-closeDone:
		if err == nil {
			t.Fatal("pending start was acknowledged before the worker exited")
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("pending start did not close the worker control channel")
	}
	f.worker.Release()
	if err := f.waitRun(t); !errors.Is(err, waitErr) {
		t.Fatalf("run error = %v, want exact worker error", err)
	}
	causes := f.records.TerminationCauses()
	if len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationCompleted {
		t.Fatalf("termination causes = %v, want [%s]", causes, lifetimerecord.LifetimeTerminationCompleted)
	}
	events := f.timeline.Snapshot()
	guardiantimeline.AssertOrder(t, events, "worker-exited", "termination-record")
}

func TestLifetimeGuardianWorkerLossRecoversWithoutOutcome(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	if err := f.waitForWorker(t); err != nil {
		t.Fatal(err)
	}
	f.worker.Release()
	err := f.waitRun(t)
	if !errors.Is(err, errLifetimeGuardianWorkerLost) {
		t.Fatalf("run error = %v, want worker loss", err)
	}
	causes := f.records.TerminationCauses()
	if len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationRecovery {
		t.Fatalf("termination causes = %v, want [%s]", causes, lifetimerecord.LifetimeTerminationRecovery)
	}
}

func TestLifetimeGuardianControlLossRecovers(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	if err := f.waitForWorker(t); err != nil {
		t.Fatal(err)
	}
	if err := f.client.Close(); err != nil {
		t.Fatalf("close control: %v", err)
	}
	f.worker.Release()
	err := f.waitRun(t)
	if !errors.Is(err, errLifetimeGuardianWorkerLost) {
		t.Fatalf("run error = %v, want control loss recovery", err)
	}
	causes := f.records.TerminationCauses()
	if len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationRecovery {
		t.Fatalf("termination causes = %v, want [%s]", causes, lifetimerecord.LifetimeTerminationRecovery)
	}
}

func (f *lifetimeGuardianTestFixture) waitForWorker(t *testing.T) error {
	t.Helper()
	ctx, cancel := f.scenarioContext(t)
	defer cancel()
	select {
	case <-f.worker.WaitEntered():
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestLifetimeGuardianDoesNotAckBeforeEmptyProof(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	emptyEntered := make(chan struct{})
	emptyRelease := make(chan bool, 1)
	f.scope.SetEmptyResults([]bool{false})
	f.scope.GateEmpty(1, emptyEntered, emptyRelease)
	if err := f.call(t, f.message(guardianwire.Hello, 0, 0)); err != nil {
		t.Fatalf("hello: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Begin, 1, 0)); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Started, 1, 303)); err != nil {
		t.Fatalf("started: %v", err)
	}
	finishDone := make(chan error, 1)
	go func() { finishDone <- f.call(t, f.message(guardianwire.Finish, 1, 0)) }()
	select {
	case <-emptyEntered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("finish did not reach empty observation")
	}
	select {
	case err := <-finishDone:
		t.Fatalf("finish acknowledged before empty proof: %v", err)
	default:
	}
	emptyRelease <- false
	if err := <-finishDone; err != nil {
		t.Fatalf("finish: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Close, 0, 0)); err != nil {
		t.Fatalf("close: %v", err)
	}
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func TestLifetimeGuardianFinishUsesImmutableWorkDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		emptyEntered := make(chan struct{})
		emptyRelease := make(chan bool, 1)
		f := newLifetimeGuardianTestFixtureWithOptionsAndContext(
			t,
			t.Context(),
			start.Add(lifetimeGuardianScenarioBudget),
			nil,
			lifetimebackend.KindProcessGroup,
			lifetimebackend.AssuranceCooperative,
			nil,
			func(scope *scopefixture.Scope) {
				scope.GateEmpty(1, emptyEntered, emptyRelease)
			},
			func(options *guardiansetup.Options) {
				options.CleanupTimeout = 20 * time.Millisecond
				options.Deadline = start.Add(time.Second)
				options.Now = time.Now
			},
		)
		f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
		f.callMust(t, "begin", f.message(guardianwire.Begin, 1, 0))
		f.callMust(t, "started", f.message(guardianwire.Started, 1, 303))
		finishDone := make(chan error, 1)
		go func() { finishDone <- f.call(t, f.message(guardianwire.Finish, 1, 0)) }()
		select {
		case <-emptyEntered:
		case <-time.After(time.Second):
			t.Fatal("finish did not reach empty observation")
		}
		select {
		case err := <-finishDone:
			t.Fatalf("finish used the shorter cleanup fallback: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
		emptyRelease <- true
		if err := <-finishDone; err != nil {
			t.Fatalf("finish after empty proof: %v", err)
		}
		f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
		f.worker.Release()
		if err := f.waitRun(t); err != nil {
			t.Fatalf("run: %v", err)
		}
	})
}

func TestLifetimeGuardianCloseUsesImmutableWorkDeadline(t *testing.T) {
	emptyEntered := make(chan struct{})
	emptyRelease := make(chan bool, 1)
	f := newLifetimeGuardianTestFixtureWithOptions(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		func(scope *scopefixture.Scope) {
			scope.GateEmpty(1, emptyEntered, emptyRelease)
		},
		func(options *guardiansetup.Options) {
			options.CleanupTimeout = 100 * time.Millisecond
			options.Deadline = time.Now().Add(2 * time.Second)
			options.Now = time.Now
		},
	)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	closeDone := make(chan error, 1)
	go func() { closeDone <- f.call(t, f.message(guardianwire.Close, 0, 0)) }()
	select {
	case <-emptyEntered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("close did not reach empty observation")
	}
	select {
	case err := <-closeDone:
		t.Fatalf("close used the shorter cleanup fallback: %v", err)
	case <-time.After(250 * time.Millisecond):
	}
	emptyRelease <- true
	if err := <-closeDone; err != nil {
		t.Fatalf("close after empty proof: %v", err)
	}
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func TestLifetimeGuardianRejectsInvalidOrdering(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	f.callRefused(t, "begin before hello", f.message(guardianwire.Begin, 1, 0), guardianwire.CodeInvalidOrder)
	if err := f.call(t, f.message(guardianwire.Hello, 0, 0)); err != nil {
		t.Fatalf("hello: %v", err)
	}
	f.callRefused(t, "finish without active launch", f.message(guardianwire.Finish, 1, 0), guardianwire.CodeInvalidOrder)
	if err := f.call(t, f.message(guardianwire.Close, 0, 0)); err != nil {
		t.Fatalf("close: %v", err)
	}
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func TestLifetimeGuardianRegistrationUsesBootID(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	if err := f.call(t, f.message(guardianwire.Hello, 0, 0)); err != nil {
		t.Fatalf("hello: %v", err)
	}
	if err := f.call(t, f.message(guardianwire.Close, 0, 0)); err != nil {
		t.Fatalf("close: %v", err)
	}
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}
	facts := f.records.RegistrationFacts()
	if facts.BootID != "test-boot" {
		t.Fatalf("registration boot ID = %q, want test-boot", facts.BootID)
	}
}
