package guardian

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	guardiancontainment "github.com/hishamkaram/delegation-layer/internal/guardian/containment"
	guardianbackoff "github.com/hishamkaram/delegation-layer/internal/guardian/internal/backoff"
	guardianrecordfixture "github.com/hishamkaram/delegation-layer/internal/guardian/internal/recordfixture"
	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/scopefixture"
	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestLifetimeGuardianOwnerBindingFailurePreventsWorkerStart(t *testing.T) {
	wantErr := errors.New("subreaper setup failed")
	f := newLifetimeGuardianTestFixtureWithScopeSetup(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		func(scope *scopefixture.Scope) { scope.SetBindErr(wantErr) },
	)
	if err := f.waitRun(t); !errors.Is(err, wantErr) {
		t.Fatalf("Run error = %v, want owner binding failure", err)
	}
	start, wait := f.worker.Counts()
	if start != 0 || wait != 0 {
		t.Fatalf("worker calls after owner binding failure = start %d wait %d", start, wait)
	}
	if len(f.records.RegistrationFactsSnapshot()) != 0 || f.records.WorkerCount() != 0 {
		t.Fatalf("owner binding failure published registration=%d worker=%d", len(f.records.RegistrationFactsSnapshot()), f.records.WorkerCount())
	}
	destroy, release := f.scope.DisposalCounts()
	if destroy != 1 || release != 1 {
		t.Fatalf("owner binding failure disposal = destroy %d release %d, want 1/1", destroy, release)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "acquire", "scope-bind-owner", "scope-destroy", "scope-release", "release")
}

func TestLifetimeGuardianScopeCollisionUsesOwnedRecoveryBeforeRetry(t *testing.T) {
	var scopeCalls int
	f := newLifetimeGuardianTestFixtureWithOptions(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		nil,
		func(options *guardiansetup.Options) {
			create := options.ScopeFactory
			options.ScopeFactory = func(plan lifetimeplan.Plan) (guardiansetup.Scope, error) {
				scopeCalls++
				if scopeCalls == 1 {
					return nil, scopeerr.ErrScopeExists
				}
				return create(plan)
			}
			options.ReconcileOwned = func(ctx context.Context) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				lifetimeGuardianTestRecordsFromOptions(t, options).Event("scope-recovery")
				return nil
			}
		},
	)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run after scope recovery: %v", err)
	}
	if scopeCalls != 2 {
		t.Fatalf("scope factory calls = %d, want collision plus one retry", scopeCalls)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "acquire", "intent", "scope-recovery", "scope", "registration", "worker-start", "release")
}

func TestLifetimeGuardianScopeCollisionRecoveryFailureDoesNotRetry(t *testing.T) {
	wantErr := errors.New("owned recovery failed")
	var scopeCalls int
	f := newLifetimeGuardianTestFixtureWithOptions(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		nil,
		func(options *guardiansetup.Options) {
			options.ScopeFactory = func(lifetimeplan.Plan) (guardiansetup.Scope, error) {
				scopeCalls++
				return nil, scopeerr.ErrScopeExists
			}
			options.ReconcileOwned = func(context.Context) error { return wantErr }
		},
	)
	if err := f.waitRun(t); !errors.Is(err, wantErr) {
		t.Fatalf("Run error = %v, want recovery failure", err)
	}
	if scopeCalls != 1 {
		t.Fatalf("scope factory calls = %d, want no retry after recovery failure", scopeCalls)
	}
	if start, wait := f.worker.Counts(); start != 0 || wait != 0 {
		t.Fatalf("worker calls after recovery failure = start %d wait %d", start, wait)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "acquire", "intent", "release")
}

func TestLifetimeGuardianScopeCollisionWithRegisteredScopeDoesNotRelaunch(t *testing.T) {
	var scopeCalls int
	f := newLifetimeGuardianTestFixtureWithOptions(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		nil,
		func(options *guardiansetup.Options) {
			records := lifetimeGuardianTestRecordsFromOptions(t, options)
			options.ScopeFactory = func(lifetimeplan.Plan) (guardiansetup.Scope, error) {
				scopeCalls++
				return nil, scopeerr.ErrScopeExists
			}
			options.ReconcileOwned = func(context.Context) error {
				records.Configure(func(script *guardianrecordfixture.Script) {
					script.ExistingRegistration, script.ExistingTermination, script.ExistingCompletion = guardianrecordfixture.Closed(t, options.OwnerKind)
				})
				return nil
			}
		},
	)
	if err := f.waitRun(t); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("Run error = %v, want terminal task after registered recovery", err)
	}
	if scopeCalls != 1 {
		t.Fatalf("scope factory calls = %d, want no relaunch after terminal recovery", scopeCalls)
	}
	if start, wait := f.worker.Counts(); start != 0 || wait != 0 {
		t.Fatalf("worker calls after terminal recovery = start %d wait %d", start, wait)
	}
}

func TestLifetimeGuardianRegistrationFailureDisposesUnregisteredScope(t *testing.T) {
	wantErr := errors.New("registration write failed")
	f := newLifetimeGuardianTestFixtureWithOptions(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		nil,
		func(options *guardiansetup.Options) {
			lifetimeGuardianTestRecordsFromOptions(t, options).Configure(func(script *guardianrecordfixture.Script) {
				script.RegistrationErr = wantErr
			})
		},
	)
	if err := f.waitRun(t); !errors.Is(err, wantErr) {
		t.Fatalf("Run error = %v, want registration failure", err)
	}
	if start, wait := f.worker.Counts(); start != 0 || wait != 0 {
		t.Fatalf("worker calls after registration failure = start %d wait %d", start, wait)
	}
	if got := f.records.TerminationCauses(); len(got) != 0 {
		t.Fatalf("unregistered failure published termination: %v", got)
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("unregistered failure disposal = destroy %d release %d, want 1/1", destroy, release)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "registration", "scope-destroy", "scope-release", "release")
}

func TestLifetimeGuardianRegistrationFailureFinalizesPublishedRegistration(t *testing.T) {
	wantErr := errors.New("registration acknowledgement failed")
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
				script.RegistrationErrors = []error{wantErr, nil}
				script.ExistingRegistration = matchingLifetimeGuardianTestRegistration(options, "test-scope")
			})
		},
	)
	if err := f.waitRun(t); !errors.Is(err, wantErr) {
		t.Fatalf("Run error = %v, want registration acknowledgement failure", err)
	}
	if got := f.records.TerminationCauses(); len(got) != 1 || got[0] != lifetimerecord.LifetimeTerminationRecovery {
		t.Fatalf("published registration termination = %v, want recovery", got)
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("published registration disposal = destroy %d release %d, want 1/1", destroy, release)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "registration", "termination-record", "scope-destroy", "scope-release", "release")
}

func TestLifetimeGuardianBindFailureFinalizesExistingRegistration(t *testing.T) {
	wantErr := errors.New("owner binding failed")
	f := newLifetimeGuardianTestFixtureWithOptions(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		func(scope *scopefixture.Scope) { scope.SetBindErr(wantErr) },
		func(options *guardiansetup.Options) {
			records := lifetimeGuardianTestRecordsFromOptions(t, options)
			records.Configure(func(script *guardianrecordfixture.Script) {
				script.ExistingRegistration = matchingLifetimeGuardianTestRegistration(options, "test-scope")
			})
		},
	)
	if err := f.waitRun(t); !errors.Is(err, wantErr) {
		t.Fatalf("Run error = %v, want binding failure", err)
	}
	if got := f.records.TerminationCauses(); len(got) != 1 || got[0] != lifetimerecord.LifetimeTerminationRecovery {
		t.Fatalf("existing registration termination = %v, want recovery", got)
	}
	if start, wait := f.worker.Counts(); start != 0 || wait != 0 {
		t.Fatalf("worker calls after binding failure = start %d wait %d", start, wait)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "scope-bind-owner", "registration", "termination-record", "scope-destroy", "scope-release", "release")
}

func TestLifetimeGuardianRegistrationFailureDoesNotDestroyWithoutTerminationRecord(t *testing.T) {
	wantErr := errors.New("registration acknowledgement failed")
	wantTerminationErr := errors.New("termination write failed")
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
				script.RegistrationErrors = []error{wantErr, nil}
				script.ExistingRegistration = matchingLifetimeGuardianTestRegistration(options, "test-scope")
				script.TerminationErr = wantTerminationErr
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
	select {
	case err := <-f.runDone:
		t.Fatalf("guardian returned before termination publication became durable: %v", err)
	case <-retryEntered:
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 0 || release != 0 {
		t.Fatalf("failed termination disposal = destroy %d release %d, want 0/0", destroy, release)
	}
	if events := f.timeline.Snapshot(); guardiantimeline.Index(events, "scope-release") >= 0 || guardiantimeline.Index(events, "release") >= 0 {
		t.Fatalf("failed termination released authority: %v", events)
	}
	close(retryRelease)
	if err := f.waitRun(t); !errors.Is(err, wantErr) {
		t.Fatalf("Run error = %v, want registration failure after resident retry", err)
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("successful termination disposal = destroy %d release %d, want 1/1", destroy, release)
	}
}

func TestLifetimeGuardianRegistrationReadFailureRetainsScope(t *testing.T) {
	wantErr := errors.New("registration write failed")
	wantReadErr := errors.New("registration read failed")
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
				script.RegistrationErr = wantErr
				script.RegistrationReadErrAfterWrite = wantReadErr
			})
			options.FinalizationBackoff = func(ctx context.Context, _ time.Duration) error {
				retryOnce.Do(func() { close(retryEntered) })
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-retryRelease:
					records.Configure(func(script *guardianrecordfixture.Script) {
						script.RegistrationReadErr = nil
						script.RegistrationErr = nil
					})
					return nil
				}
			}
		},
	)
	select {
	case err := <-f.runDone:
		t.Fatalf("guardian returned while registration state was unreadable: %v", err)
	case <-retryEntered:
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 0 || release != 0 {
		t.Fatalf("unreadable registration disposal = destroy %d release %d, want 0/0", destroy, release)
	}
	if events := f.timeline.Snapshot(); guardiantimeline.Index(events, "scope-release") >= 0 || guardiantimeline.Index(events, "release") >= 0 {
		t.Fatalf("unreadable registration released authority: %v", events)
	}
	close(retryRelease)
	err := f.waitRun(t)
	if !errors.Is(err, wantErr) || !errors.Is(err, wantReadErr) {
		t.Fatalf("Run error = %v, want write and read failures", err)
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("resolved unreadable registration disposal = destroy %d release %d, want 1/1", destroy, release)
	}
}

func TestLifetimeGuardianMarkedRegistrationAbsenceRetainsScope(t *testing.T) {
	wantErr := errors.New("registration write failed")
	wantReadErr := errors.Join(taskfault.ErrIdentityMismatch, os.ErrNotExist)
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
				script.RegistrationErr = wantErr
				script.RegistrationReadErrAfterWrite = wantReadErr
			})
			options.FinalizationBackoff = func(ctx context.Context, _ time.Duration) error {
				retryOnce.Do(func() { close(retryEntered) })
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-retryRelease:
					records.Configure(func(script *guardianrecordfixture.Script) {
						script.RegistrationReadErr = nil
						script.RegistrationErr = nil
					})
					return nil
				}
			}
		},
	)
	select {
	case err := <-f.runDone:
		t.Fatalf("guardian disposed scope while registration was unverifiable: %v", err)
	case <-retryEntered:
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 0 || release != 0 {
		t.Fatalf("marked missing registration disposal = destroy %d release %d, want 0/0", destroy, release)
	}
	close(retryRelease)
	err := f.waitRun(t)
	if !errors.Is(err, wantErr) || !errors.Is(err, wantReadErr) {
		t.Fatalf("Run error = %v, want write and marked read failures", err)
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("resolved marked registration disposal = destroy %d release %d, want 1/1", destroy, release)
	}
}

func TestLifetimeGuardianConflictingRegistrationDisposesOnlyNewScope(t *testing.T) {
	wantErr := errors.New("registration write failed")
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
				script.RegistrationErr = wantErr
				script.ExistingRegistration = matchingLifetimeGuardianTestRegistration(options, "different-scope")
			})
		},
	)
	err := f.waitRun(t)
	if !errors.Is(err, wantErr) || !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("Run error = %v, want write failure and identity mismatch", err)
	}
	if got := f.records.TerminationCauses(); len(got) != 0 {
		t.Fatalf("conflicting registration published termination: %v", got)
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("conflicting registration disposal = destroy %d release %d, want 1/1", destroy, release)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "registration", "scope-destroy", "scope-release", "release")
}

func TestLifetimeGuardianRecordsExactWorkerWaitBeforeResourceCleanup(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}
	waits := f.records.RecordedWorkerWaits()
	if len(waits) != 1 || waits[0].Result != lifetimerecord.LifetimeWorkerWaitSuccess || waits[0].ExitCode == nil || *waits[0].ExitCode != 0 || waits[0].WorkerSHA256 == "" {
		t.Fatalf("worker Wait records = %+v, want one qualified success", waits)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "termination-record", "worker-exited", "worker-wait-record", "scope-destroy", "scope-release", "release")
}

func TestLifetimeGuardianRecordsExactWorkerWaitFailure(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	wantErr := errors.New("inspection worker failed")
	f.worker.SetWaitError(wantErr)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); !errors.Is(err, wantErr) {
		t.Fatalf("run error = %v, want worker failure", err)
	}
	waits := f.records.RecordedWorkerWaits()
	if len(waits) != 1 || waits[0].Result != lifetimerecord.LifetimeWorkerWaitError || waits[0].ExitCode != nil {
		t.Fatalf("worker Wait records = %+v, want one exact wait-error", waits)
	}
}

// A Wait that failed before reaping the child proves nothing about the
// worker's exit, so its wait-error is recorded only after the exact worker is
// proven absent, retrying a failed proof rather than closing the lifetime.
func TestLifetimeGuardianUnreapedWaitFailureRecordsAfterWorkerAbsence(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	wantErr := errors.New("waitid refused before reap")
	f.worker.SetWaitError(wantErr)
	f.worker.FailAbsence(errors.New("injected absence inspection failure"))
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); !errors.Is(err, wantErr) {
		t.Fatalf("run error = %v, want worker failure", err)
	}
	absentCalls := f.worker.AbsenceCalls()
	if absentCalls != 2 {
		t.Fatalf("absence proof attempts = %d, want a retry after the failed one", absentCalls)
	}
	waits := f.records.RecordedWorkerWaits()
	if len(waits) != 1 || waits[0].Result != lifetimerecord.LifetimeWorkerWaitError || waits[0].ExitCode != nil {
		t.Fatalf("worker Wait records = %+v, want one exact wait-error", waits)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "worker-exited", "worker-absent", "worker-wait-record", "release")
}

func TestLifetimeGuardianWorkerWaitRetriesLaterScopeReleaseFailure(t *testing.T) {
	wantErr := errors.New("scope release failed")
	f := newLifetimeGuardianTestFixtureWithScopeSetup(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		func(scope *scopefixture.Scope) {
			scope.SetReleaseErrors([]error{wantErr, wantErr, wantErr})
		},
	)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run error = %v, want resident scope release retry to succeed", err)
	}
	waits := f.records.RecordedWorkerWaits()
	if len(waits) != 1 || waits[0].Result != lifetimerecord.LifetimeWorkerWaitSuccess {
		t.Fatalf("cleanup rewrote exact worker Wait: %+v", waits)
	}
	if _, release := f.scope.DisposalCounts(); release != 4 {
		t.Fatalf("scope release calls = %d, want three failed attempts plus a resident retry", release)
	}
}

func TestLifetimeGuardianWorkerWaitRecordWaitsForExactWorkerExit(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.guardian.options.CleanupTimeout = 100 * time.Millisecond
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	select {
	case err := <-f.runDone:
		t.Fatalf("guardian released ownership before exact Wait: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if waits := f.records.RecordedWorkerWaits(); len(waits) != 0 {
		t.Fatalf("worker Wait record published before exact exit: %+v", waits)
	}
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run after worker exit: %v", err)
	}
	if waits := f.records.RecordedWorkerWaits(); len(waits) != 1 {
		t.Fatalf("worker Wait records = %d, want 1 after exact exit", len(waits))
	}
}

func TestLifetimeGuardianOwnsWaitBeforeWorkerRecordPersistence(t *testing.T) {
	recordEntered := make(chan struct{})
	recordRelease := make(chan struct{})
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
				script.WorkerRecordEntered = recordEntered
				script.WorkerRecordRelease = recordRelease
			})
		},
	)
	select {
	case <-recordEntered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("worker record persistence did not start")
	}
	select {
	case <-f.worker.WaitEntered():
	case <-time.After(hanglimit.Duration):
		t.Fatal("guardian did not own Wait before worker persistence")
	}
	f.worker.Release()
	close(recordRelease)
	if err := f.waitRun(t); !errors.Is(err, errLifetimeGuardianWorkerLost) {
		t.Fatalf("early worker exit error = %v, want worker-lost recovery", err)
	}
	startCalls, waitCalls := f.worker.Counts()
	if startCalls != 1 || waitCalls != 1 {
		t.Fatalf("worker ownership = start %d wait %d, want exactly 1/1", startCalls, waitCalls)
	}
	if waits := f.records.RecordedWorkerWaits(); len(waits) != 1 || waits[0].WorkerSHA256 == "" {
		t.Fatalf("exact worker Wait was not durably qualified: %+v", waits)
	}
}

func TestLifetimeGuardianFixtureCleanupReleasesBlockedWorkerRecord(t *testing.T) {
	entered := make(chan struct{})
	blocked := make(chan struct{})
	if ok := t.Run("blocked-worker-record", func(t *testing.T) {
		newLifetimeGuardianTestFixtureWithOptions(
			t,
			nil,
			lifetimebackend.KindProcessGroup,
			lifetimebackend.AssuranceCooperative,
			nil,
			nil,
			func(options *guardiansetup.Options) {
				records := lifetimeGuardianTestRecordsFromOptions(t, options)
				records.Configure(func(script *guardianrecordfixture.Script) {
					script.WorkerRecordEntered = entered
					script.WorkerRecordRelease = blocked
				})
			},
		)
		select {
		case <-entered:
		case <-time.After(hanglimit.Duration):
			t.Fatal("worker record persistence did not start")
		}
	}); !ok {
		t.Fatal("fixture cleanup did not release its blocked worker record")
	}
}

func TestLifetimeGuardianRetriesAmbiguousWorkerIdentityBeforeServing(t *testing.T) {
	wantErr := errors.Join(prooferr.ErrUncertainDurability, errors.New("worker record barrier failed"))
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
				script.WorkerErrors = []error{wantErr}
				script.WorkerCommitOnError = true
			})
			options.WaitRecordRetry = func(context.Context) error { return nil }
			options.FinalizationBackoff = func(context.Context, time.Duration) error { return nil }
		},
	)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("Run after ambiguous worker identity publication: %v", err)
	}
	workerAttempts := f.records.WorkerCount()
	if workerAttempts != 2 {
		t.Fatalf("worker identity attempts = %d, want ambiguous write plus exact replay", workerAttempts)
	}
	waits := f.records.RecordedWorkerWaits()
	if len(waits) != 1 || waits[0].WorkerSHA256 == "" || waits[0].ChildPID != 303 {
		t.Fatalf("worker Wait = %+v, want identity-qualified exact child", waits)
	}
}

func TestLifetimeGuardianWaitPublicationRetriesBeforeReleasingAuthority(t *testing.T) {
	wantErr := errors.New("worker Wait publication failed")
	retryEntered := make(chan struct{})
	retryRelease := make(chan struct{})
	f := newLifetimeGuardianTestFixtureWithOptions(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		nil,
		func(options *guardiansetup.Options) {
			lifetimeGuardianTestRecordsFromOptions(t, options).Configure(func(script *guardianrecordfixture.Script) {
				script.WorkerWaitErrors = []error{wantErr, nil}
			})
			options.WaitRecordRetry = func(ctx context.Context) error {
				close(retryEntered)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-retryRelease:
					return nil
				}
			}
		},
	)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	select {
	case <-retryEntered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("guardian did not retry Wait publication")
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 0 || release != 0 {
		t.Fatalf("unpublished Wait disposal = destroy %d release %d, want 0/0", destroy, release)
	}
	if events := f.timeline.Snapshot(); guardiantimeline.Index(events, "release") >= 0 {
		t.Fatalf("unpublished Wait released lifetime owner: %v", events)
	}
	close(retryRelease)
	if err := f.waitRun(t); err != nil {
		t.Fatalf("Run error after durable Wait retry = %v", err)
	}
	waits := f.records.RecordedWorkerWaits()
	if len(waits) != 2 || waits[0] != waits[1] {
		t.Fatalf("Wait retry changed its frozen candidate: %+v", waits)
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("durable Wait disposal = destroy %d release %d, want 1/1", destroy, release)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "worker-wait-record", "scope-destroy", "scope-release", "release")
}

// A started worker whose identity could not be observed still owns an exact
// child Wait. A transient failure to publish that unbound Wait, even one that
// also carries an identity-mismatch cause, keeps the owner and scope until the
// Wait is durable, then the lifetime closes (#249).
func TestLifetimeGuardianUnboundWaitPublicationRetriesBeforeReleasingAuthority(t *testing.T) {
	observeErr := errors.New("worker identity unobservable")
	transient := errors.Join(taskfault.ErrIdentityMismatch, syscall.EIO)
	retryEntered := make(chan struct{})
	retryRelease := make(chan struct{})
	// The retry waits on an uncancellable cleanup context, so it is released
	// on every exit; otherwise a failed assertion would leave the fixture
	// cleanup waiting for the guardian forever.
	var releaseOnce sync.Once
	releaseRetry := func() { releaseOnce.Do(func() { close(retryRelease) }) }
	f := newLifetimeGuardianTestFixtureWithOptions(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		nil,
		func(options *guardiansetup.Options) {
			options.ObserveWorker = func(*exec.Cmd) (processidentity.ProcessRef, error) {
				return processidentity.ProcessRef{}, observeErr
			}
			lifetimeGuardianTestRecordsFromOptions(t, options).Configure(func(script *guardianrecordfixture.Script) {
				script.WorkerWaitErrors = []error{transient, nil}
			})
			options.WaitRecordRetry = func(ctx context.Context) error {
				close(retryEntered)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-retryRelease:
					return nil
				}
			}
		},
	)
	// Registered after the fixture, so it runs before the fixture's cleanup.
	t.Cleanup(releaseRetry)
	f.worker.Release()
	select {
	case <-retryEntered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("guardian did not retry unbound Wait publication")
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 0 || release != 0 {
		t.Fatalf("unpublished unbound Wait disposal = destroy %d release %d, want 0/0", destroy, release)
	}
	if events := f.timeline.Snapshot(); guardiantimeline.Index(events, "release") >= 0 {
		t.Fatalf("unpublished unbound Wait released lifetime owner: %v", events)
	}
	releaseRetry()
	if err := f.waitRun(t); !errors.Is(err, observeErr) {
		t.Fatalf("Run error after durable unbound Wait = %v, want observation failure", err)
	}
	waits := f.records.RecordedWorkerWaits()
	// Compare values: each candidate's exit code is a separate pointer.
	if len(waits) != 2 || !reflect.DeepEqual(waits[0], waits[1]) || waits[0].WorkerSHA256 != "" || waits[0].ChildPID <= 0 {
		t.Fatalf("unbound Wait retry = %+v, want two identical unbound child Waits", waits)
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("durable unbound Wait disposal = destroy %d release %d, want 1/1", destroy, release)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "worker-wait-record", "scope-destroy", "scope-release", "release")
}

func TestLifetimeGuardianDeadlineRetriesTerminationBeforeWorkerWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The bubble's fake clock drives the 500ms deadline, the finalization
		// retries and the cleanup budget; every channel, pipe and run context is
		// created inside it. The scenario deadline is on that same clock.
		start := time.Now()
		f := newLifetimeGuardianTestFixtureWithOptionsAndContext(
			t,
			t.Context(),
			start.Add(lifetimeGuardianScenarioBudget),
			nil,
			lifetimebackend.KindProcessGroup,
			lifetimebackend.AssuranceCooperative,
			nil,
			func(scope *scopefixture.Scope) {
				scope.SetEmptyResults([]bool{false, false, false, false, false, true})
				scope.SetTerminateErrors([]error{
					scopeerr.ErrUnverifiableLaunch,
					scopeerr.ErrUnverifiableLaunch,
					nil,
				})
			},
			func(options *guardiansetup.Options) {
				options.Deadline = start.Add(500 * time.Millisecond)
				options.Now = time.Now
				options.CleanupTimeout = 100 * time.Millisecond
			},
		)
		f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
		if err := f.waitForWorker(t); err != nil {
			t.Fatal(err)
		}

		terminationDeadline := time.Now().Add(2 * time.Second)
		for len(f.records.TerminationCauses()) == 0 && time.Now().Before(terminationDeadline) {
			time.Sleep(time.Millisecond)
		}
		if causes := f.records.TerminationCauses(); len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationBudget {
			t.Fatalf("termination causes before worker release = %v, want [%s]", causes, lifetimerecord.LifetimeTerminationBudget)
		}
		if waits := f.records.RecordedWorkerWaits(); len(waits) != 0 {
			t.Fatalf("worker Wait was recorded before worker release: %+v", waits)
		}
		events := f.timeline.Snapshot()
		if guardiantimeline.Index(events, "worker-exited") >= 0 || guardiantimeline.Index(events, "scope-destroy") >= 0 || guardiantimeline.Index(events, "release") >= 0 {
			t.Fatalf("guardian released worker or scope before exact Wait: %v", events)
		}
		empty, terminate, _ := f.scope.Counts()
		if empty != 6 || terminate != 3 {
			t.Fatalf("deadline finalization calls empty=%d terminate=%d, want 6/3", empty, terminate)
		}

		f.worker.Release()
		err := f.waitRun(t)
		if !errors.Is(err, errLifetimeGuardianDeadline) {
			t.Fatalf("Run error = %v, want deadline", err)
		}
		guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "termination-record", "worker-exited", "worker-wait-record", "scope-destroy", "scope-release", "release")
	})
}

func TestReleaseLifetimeScopeRetriesTransientFailure(t *testing.T) {
	wantErr := errors.New("transient release failure")
	scope := new(scopefixture.Scope)
	scope.SetReleaseErrors([]error{wantErr, nil})
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err := guardiancontainment.Release(ctx, scope); err != nil {
		t.Fatalf("release retry: %v", err)
	}
	_, _, closeCalls := scope.Counts()
	if closeCalls != 2 {
		t.Fatalf("release calls = %d, want 2", closeCalls)
	}
}

func TestLifetimeFinalizationBackoffGrowsAndCaps(t *testing.T) {
	delay := guardianbackoff.Initial
	want := []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond, 1600 * time.Millisecond, 3200 * time.Millisecond, 5 * time.Second, 5 * time.Second}
	for index, expected := range want {
		if delay != expected {
			t.Fatalf("backoff[%d] = %s, want %s", index, delay, expected)
		}
		delay = guardianbackoff.Next(delay)
	}
}
